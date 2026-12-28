package radio

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// What a node takes in an MQTT message, from the firmware's mesh.options and
// MAX_TO_FROM_RADIO_SIZE.
const (
	maxMQTTProxyTopic   = 59
	maxMQTTProxyPayload = 435
	maxToRadioSize      = 512

	mqttProxyWriteTimeout = 5 * time.Second
)

// ErrMQTTProxyTooLarge is returned for a message which the node can't take.
var ErrMQTTProxyTooLarge = errors.New("MQTT message is too large for the node")

// MQTTProxySetup is what the connected node needs from an MQTT proxy.
type MQTTProxySetup struct {
	// Link is the connection to the node, which SendMQTTProxy takes.
	Link    LinkID
	NodeNum uint32
	// Config is nil if the node sent none.
	Config *generated.ModuleConfig_MQTTConfig
	// DownlinkChannels are the names of the channels with downlink enabled, as
	// they are used in topics. An empty one is a name which isn't known.
	DownlinkChannels []string
}

// mqttProxyCollector gathers the setup from a download. It must be given only
// what the node tells about itself, never the admin responses of other nodes.
type mqttProxyCollector struct {
	config   *generated.ModuleConfig_MQTTConfig
	lora     *generated.Config_LoRaConfig
	channels map[int32]*generated.Channel
}

func (c *mqttProxyCollector) reset() {
	*c = mqttProxyCollector{channels: make(map[int32]*generated.Channel)}
}

func (c *mqttProxyCollector) apply(wire *generated.FromRadio) {
	if config := wire.GetModuleConfig().GetMqtt(); config != nil {
		c.config = config
	}
	if lora := wire.GetConfig().GetLora(); lora != nil {
		c.lora = lora
	}
	if channel := wire.GetChannel(); channel != nil {
		c.channels[channel.GetIndex()] = channel
	}
}

func (c *mqttProxyCollector) setup(nodeNum uint32) *MQTTProxySetup {
	setup := &MQTTProxySetup{NodeNum: nodeNum, Config: c.config}
	for _, index := range slices.Sorted(maps.Keys(c.channels)) {
		channel := c.channels[index]
		if channel.GetRole() == generated.Channel_DISABLED || !channel.GetSettings().GetDownlinkEnabled() {
			continue
		}
		// Not trimmed, because the firmware uses the name as it is.
		name := channel.GetSettings().GetName()
		if name == "" && c.lora != nil {
			name = ModemPresetTitle(c.lora.GetUsePreset(), int32(c.lora.GetModemPreset()))
		}
		setup.DownlinkChannels = append(setup.DownlinkChannels, name)
	}

	return setup
}

// EncodeMQTTProxy wraps a message from the broker for the node.
func (c *MeshtasticCodec) EncodeMQTTProxy(msg *generated.MqttClientProxyMessage) ([]byte, error) {
	size := max(len(msg.GetData()), len(msg.GetText()))
	if len(msg.GetTopic()) > maxMQTTProxyTopic || size > maxMQTTProxyPayload {
		return nil, fmt.Errorf("%w: topic %d bytes, payload %d", ErrMQTTProxyTooLarge, len(msg.GetTopic()), size)
	}
	payload, err := proto.Marshal(&generated.ToRadio{
		PayloadVariant: &generated.ToRadio_MqttClientProxyMessage{MqttClientProxyMessage: msg},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal MQTT proxy message: %w", err)
	}
	if len(payload) > maxToRadioSize {
		return nil, fmt.Errorf("%w: frame %d bytes", ErrMQTTProxyTooLarge, len(payload))
	}

	return payload, nil
}

// proxyGate is open while the node takes MQTT messages. Firmware drops them until
// it has sent everything asked for with want_config. The zero gate is closed.
type proxyGate struct {
	mu sync.Mutex
	// opened is closed when the gate opens. It is a channel, so that waiting can
	// be given up.
	opened chan struct{}
	open   bool
	// awaited is the request whose answer opens the gate.
	awaited uint32
}

// shut closes the gate until the request with this id is answered.
func (g *proxyGate) shut(awaited uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.awaited = awaited
	if g.open || g.opened == nil {
		g.opened = make(chan struct{})
		g.open = false
	}
}

// answered opens the gate, unless another request has been made since.
func (g *proxyGate) answered(id uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open || id != g.awaited || g.opened == nil {
		return
	}
	g.open = true
	close(g.opened)
}

// wait reports an error if ctx has ended before the gate was open.
func (g *proxyGate) wait(ctx context.Context) error {
	g.mu.Lock()
	if g.opened == nil {
		g.opened = make(chan struct{})
	}
	opened := g.opened
	g.mu.Unlock()
	select {
	case <-opened:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SendMQTTProxy hands a message from the broker to the node of the connection
// link, which is the one of its MQTTProxySetup. It waits until that node takes
// such messages, or until ctx or the connection ends. A message never gets to
// another connection.
func (s *Service) SendMQTTProxy(ctx context.Context, link LinkID, msg *generated.MqttClientProxyMessage) error {
	ticket := s.ticketFor(link)
	payload, err := s.codec.EncodeMQTTProxy(msg)
	if err != nil {
		return err
	}
	// Bound before the check, so that the wait ends with the connection which was
	// checked.
	waitCtx, release := s.boundToLink(ctx)
	defer release()
	if !s.liveLink(ticket) {
		return ErrNotConnected
	}
	if err := s.proxyGate.wait(waitCtx); err != nil {
		return fmt.Errorf("wait for the node: %w", s.linkError(ticket, err))
	}
	writeCtx, cancel := context.WithTimeout(ctx, mqttProxyWriteTimeout)
	defer cancel()
	if err := s.writeFrame(writeCtx, ticket, payload, dataFrame); err != nil {
		return fmt.Errorf("send MQTT proxy frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(payload)), Len: len(payload)})

	return nil
}

// Package radiotest has a scripted node for tests which run the radio service.
package radiotest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/transport"
)

const (
	// NodeNum is the number of the scripted node.
	NodeNum uint32 = 1
	// PeerNum is the sender of the messages made by Text.
	PeerNum uint32 = 2

	slotCount = 8
)

// Node is a transport to a node which answers want_config with its channels,
// reads them back over admin messages and lets them be changed. It runs the
// LongFast preset until SetPreset.
type Node struct {
	transport.Transport
	frames chan []byte
	drops  chan struct{}

	mu sync.Mutex
	// nodeCount and peers make up the node list, which is left out while the
	// count is 0.
	nodeCount uint32
	peers     []uint32
	// channels has the names of the used slots; the first is the primary.
	channels []string
	preset   generated.Config_LoRaConfig_ModemPreset
	queued   []*generated.FromRadio
	held     bool
	heldID   uint32
	requests []uint32
	texts    []*generated.MeshPacket
	// mqtt is left out of downloads while it is nil.
	mqtt     *generated.ModuleConfig_MQTTConfig
	downlink []int
	proxied  []*generated.MqttClientProxyMessage
	// num is the current number, and renumber the one which the next
	// set_config changes it to.
	num      uint32
	renumber uint32
}

// NewNode makes a node with channels of the given names.
func NewNode(channels ...string) *Node {
	return &Node{frames: make(chan []byte, 1024), drops: make(chan struct{}, 1), channels: channels, num: NodeNum}
}

func (n *Node) Name() string { return "test" }

// StatusTarget is what a configured transport reports.
func (n *Node) StatusTarget() string { return "test-node" }

func (n *Node) Connect(context.Context) error { return nil }

func (n *Node) Close() error { return nil }

func (n *Node) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case frame := <-n.frames:
		return frame, nil
	case <-n.drops:
		return nil, errors.New("connection dropped")
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %w", transport.ErrIdle, ctx.Err())
		}

		return nil, ctx.Err()
	}
}

func (n *Node) WriteFrame(_ context.Context, payload []byte) error {
	var wire generated.ToRadio
	if err := proto.Unmarshal(payload, &wire); err != nil {
		return err
	}
	if id := wire.GetWantConfigId(); id != 0 {
		n.download(id)
	}
	if message := wire.GetMqttClientProxyMessage(); message != nil {
		n.mu.Lock()
		n.proxied = append(n.proxied, message)
		n.mu.Unlock()
	}
	packet := wire.GetPacket()
	switch packet.GetDecoded().GetPortnum() {
	case generated.PortNum_TEXT_MESSAGE_APP:
		n.mu.Lock()
		n.texts = append(n.texts, packet)
		n.mu.Unlock()
	case generated.PortNum_ADMIN_APP:
		return n.admin(packet)
	}

	return nil
}

// SetChannels changes the channels, as another client would.
func (n *Node) SetChannels(channels ...string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.channels = channels
}

// SetPreset changes the modem preset, as another client would.
func (n *Node) SetPreset(preset generated.Config_LoRaConfig_ModemPreset) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.preset = preset
}

// SetMQTT gives downloads an MQTT config.
func (n *Node) SetMQTT(config *generated.ModuleConfig_MQTTConfig) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.mqtt = config
}

// SetDownlink sets which channels have downlink enabled, by their index.
func (n *Node) SetDownlink(channels ...int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.downlink = channels
}

// AfterDownload queues frames which follow the next completed download.
func (n *Node) AfterDownload(frames ...*generated.FromRadio) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.queued = append(n.queued, frames...)
}

// SetNodes gives downloads a node list: the node itself and the peers, out of
// count entries which the node announces.
func (n *Node) SetNodes(count uint32, peers ...uint32) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.nodeCount, n.peers = count, peers
}

// Renumber makes the next set_config change the node's number, as firmware 2.8
// does with the first region: it tells so instead of acknowledging the write, and
// no longer answers to the old number.
func (n *Node) Renumber(num uint32) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.renumber = num
}

// Drop makes the current connection fail. The next one works again.
func (n *Node) Drop() {
	n.drops <- struct{}{}
}

// Hold keeps downloads from completing until Release.
func (n *Node) Hold() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.held = true
}

// Release completes the last held download.
func (n *Node) Release() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.held = false
	if n.heldID != 0 {
		n.completeLocked(n.heldID)
		n.heldID = 0
	}
}

// Reboot makes the node tell that it has restarted.
func (n *Node) Reboot() {
	n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Rebooted{Rebooted: true}})
}

// RebootAs restarts the node under a new number.
func (n *Node) RebootAs(num uint32) {
	n.mu.Lock()
	n.num = num
	n.mu.Unlock()
	n.Reboot()
}

// Send delivers a frame from the node.
func (n *Node) Send(wire *generated.FromRadio) {
	payload, err := proto.Marshal(wire)
	if err != nil {
		panic(err)
	}
	n.frames <- payload
}

// Requests returns the ids of the want_config requests received so far.
func (n *Node) Requests() []uint32 {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.Clone(n.requests)
}

// Texts returns the text messages written to the node.
func (n *Node) Texts() []*generated.MeshPacket {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.Clone(n.texts)
}

// ProxyMessages returns the MQTT messages written to the node.
func (n *Node) ProxyMessages() []*generated.MqttClientProxyMessage {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.Clone(n.proxied)
}

// Text makes a channel message from another node.
func Text(channel, id uint32, body string) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
		From: PeerNum, To: ^uint32(0), Channel: channel, Id: id,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: generated.PortNum_TEXT_MESSAGE_APP, Payload: []byte(body),
		}},
	}}}
}

func (n *Node) channelLocked(index int) *generated.Channel {
	channel := &generated.Channel{Index: int32(index), Settings: &generated.ChannelSettings{}} //nolint:gosec // a slot number
	if index < len(n.channels) {
		channel.Role = generated.Channel_SECONDARY
		if index == 0 {
			channel.Role = generated.Channel_PRIMARY
		}
		channel.Settings = &generated.ChannelSettings{
			Name: n.channels[index], Psk: []byte{1}, DownlinkEnabled: slices.Contains(n.downlink, index),
		}
	}

	return channel
}

func (n *Node) download(id uint32) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requests = append(n.requests, id)
	n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{
		MyNodeNum: n.num, NodedbCount: n.nodeCount,
	}}})
	// As in firmware, the node's own entry comes before the channels and the
	// others after the config.
	if n.nodeCount > 0 {
		n.sendNodeInfo(n.num)
	}
	for index := range slotCount {
		n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Channel{Channel: n.channelLocked(index)}})
	}
	n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Config{Config: n.loraLocked()}})
	if n.mqtt != nil {
		n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ModuleConfig{ModuleConfig: &generated.ModuleConfig{
			PayloadVariant: &generated.ModuleConfig_Mqtt{Mqtt: n.mqtt},
		}}})
	}
	if n.nodeCount > 0 {
		for _, peer := range n.peers {
			n.sendNodeInfo(peer)
		}
	}
	if n.held {
		n.heldID = id

		return
	}
	n.completeLocked(id)
}

func (n *Node) sendNodeInfo(num uint32) {
	n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{NodeInfo: &generated.NodeInfo{Num: num}}})
}

func (n *Node) completeLocked(id uint32) {
	n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: id}})
	for _, frame := range n.queued {
		n.Send(frame)
	}
	n.queued = nil
}

func (n *Node) loraLocked() *generated.Config {
	return &generated.Config{PayloadVariant: &generated.Config_Lora{
		Lora: &generated.Config_LoRaConfig{UsePreset: true, ModemPreset: n.preset},
	}}
}

// admin answers a channel or LoRa config read, or applies a write and
// acknowledges it.
func (n *Node) admin(packet *generated.MeshPacket) error {
	var message generated.AdminMessage
	if err := proto.Unmarshal(packet.GetDecoded().GetPayload(), &message); err != nil {
		return err
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if packet.GetTo() != n.num {
		return nil
	}
	var response *generated.AdminMessage
	if index := message.GetGetChannelRequest(); index != 0 {
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetChannelResponse{
			GetChannelResponse: n.channelLocked(int(index) - 1),
		}}
	}
	if _, ok := message.GetPayloadVariant().(*generated.AdminMessage_GetConfigRequest); ok &&
		message.GetGetConfigRequest() == generated.AdminMessage_LORA_CONFIG {
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetConfigResponse{
			GetConfigResponse: n.loraLocked(),
		}}
	}
	if response != nil {
		payload, err := proto.Marshal(response)
		if err != nil {
			return err
		}
		n.reply(packet.GetId(), generated.PortNum_ADMIN_APP, payload)

		return nil
	}
	if lora := message.GetSetConfig().GetLora(); lora != nil {
		n.preset = lora.GetModemPreset()
	}
	if message.GetSetConfig() != nil && n.renumber != 0 {
		n.num, n.renumber = n.renumber, 0
		n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: n.num}}})

		return nil
	}
	if channel := message.GetSetChannel(); channel != nil {
		index := int(channel.GetIndex())
		for len(n.channels) <= index {
			n.channels = append(n.channels, "")
		}
		n.channels[index] = channel.GetSettings().GetName()
		if channel.GetRole() == generated.Channel_DISABLED {
			// Only trailing slots are disabled by the tests.
			n.channels = n.channels[:index]
		}
	}
	n.reply(packet.GetId(), generated.PortNum_ROUTING_APP, nil)

	return nil
}

func (n *Node) reply(requestID uint32, port generated.PortNum, payload []byte) {
	n.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
		From: n.num, To: n.num, Id: requestID + 1,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: port, Payload: payload, RequestId: requestID,
		}},
	}}})
}

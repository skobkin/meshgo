package radio

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

func newTestCodec(t *testing.T) *MeshtasticCodec {
	t.Helper()
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}

	return codec
}

func TestDecodeMQTTProxyMessage(t *testing.T) {
	data := &generated.MqttClientProxyMessage{
		Topic: "msh/2/e/LongFast/!00000001", Retained: true,
		PayloadVariant: &generated.MqttClientProxyMessage_Data{Data: []byte{1, 0, 255}},
	}
	text := &generated.MqttClientProxyMessage{
		Topic:          "msh/2/json/LongFast/!00000001",
		PayloadVariant: &generated.MqttClientProxyMessage_Text{Text: "{}"},
	}
	for name, message := range map[string]*generated.MqttClientProxyMessage{"data": data, "text": text} {
		t.Run(name, func(t *testing.T) {
			frame := decodeWire(t, newTestCodec(t), &generated.FromRadio{
				PayloadVariant: &generated.FromRadio_MqttClientProxyMessage{MqttClientProxyMessage: message},
			})
			if !proto.Equal(frame.MQTTProxyMessage, message) {
				t.Fatalf("got %v, want %v", frame.MQTTProxyMessage, message)
			}
			if frame.DownloadFrame {
				t.Fatal("a proxy message is not a part of a download")
			}
		})
	}
}

// proxyChannel makes a channel as a node sends it.
func proxyChannel(index int32, role generated.Channel_Role, name string, downlink bool) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Channel{Channel: &generated.Channel{
		Index: index, Role: role, Settings: &generated.ChannelSettings{Name: name, DownlinkEnabled: downlink},
	}}}
}

func mqttConfigFrame(address string) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_ModuleConfig{
		ModuleConfig: &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Mqtt{
			Mqtt: &generated.ModuleConfig_MQTTConfig{Enabled: true, ProxyToClientEnabled: true, Address: address},
		}},
	}}
}

func loraFrame(lora *generated.Config_LoRaConfig) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Config{
		Config: &generated.Config{PayloadVariant: &generated.Config_Lora{Lora: lora}},
	}}
}

// adminResponse makes the answer of another node which this app administers.
func adminResponse(t *testing.T, message *generated.AdminMessage) *generated.FromRadio {
	t.Helper()
	payload, err := proto.Marshal(message)
	if err != nil {
		t.Fatalf("marshal admin message: %v", err)
	}

	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
		From: 2, To: 1, Id: 5,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: generated.PortNum_ADMIN_APP, Payload: payload, RequestId: 4,
		}},
	}}}
}

func TestMQTTProxySetup(t *testing.T) {
	const (
		primary   = generated.Channel_PRIMARY
		secondary = generated.Channel_SECONDARY
		disabled  = generated.Channel_DISABLED
	)
	myInfo := &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 1}}}
	longFast := loraFrame(&generated.Config_LoRaConfig{UsePreset: true})

	tests := map[string]struct {
		frames      []*generated.FromRadio
		wantAddress string
		wantNone    bool // no MQTT config
		wantNames   []string
	}{
		"own names": {
			frames: []*generated.FromRadio{
				myInfo, proxyChannel(0, primary, "Home", true), proxyChannel(1, secondary, "Friends", true), longFast, mqttConfigFrame("a"),
			},
			wantAddress: "a", wantNames: []string{"Home", "Friends"},
		},
		"a trailing space stays": {
			frames:      []*generated.FromRadio{myInfo, proxyChannel(0, primary, "Home ", true), longFast, mqttConfigFrame("a")},
			wantAddress: "a", wantNames: []string{"Home "},
		},
		"unnamed": {
			frames:      []*generated.FromRadio{myInfo, proxyChannel(0, primary, "", true), longFast, mqttConfigFrame("a")},
			wantAddress: "a", wantNames: []string{"LongFast"},
		},
		"unnamed with an unknown preset": {
			frames: []*generated.FromRadio{
				myInfo, proxyChannel(0, primary, "", true),
				loraFrame(&generated.Config_LoRaConfig{UsePreset: true, ModemPreset: 99}), mqttConfigFrame("a"),
			},
			wantAddress: "a", wantNames: []string{""},
		},
		"unnamed without a LoRa config": {
			frames:      []*generated.FromRadio{myInfo, proxyChannel(0, primary, "", true), mqttConfigFrame("a")},
			wantAddress: "a", wantNames: []string{""},
		},
		"unnamed with own modem settings": {
			frames: []*generated.FromRadio{
				myInfo, proxyChannel(0, primary, "", true), loraFrame(&generated.Config_LoRaConfig{}), mqttConfigFrame("a"),
			},
			wantAddress: "a", wantNames: []string{"Custom"},
		},
		"disabled and without downlink": {
			frames: []*generated.FromRadio{
				myInfo, proxyChannel(0, primary, "Home", false), proxyChannel(1, secondary, "Friends", true),
				proxyChannel(2, disabled, "Old", true), longFast, mqttConfigFrame("a"),
			},
			wantAddress: "a", wantNames: []string{"Friends"},
		},
		"no MQTT config": {
			frames:   []*generated.FromRadio{myInfo, proxyChannel(0, primary, "Home", true), longFast},
			wantNone: true, wantNames: []string{"Home"},
		},
		"the last download counts": {
			frames: []*generated.FromRadio{
				myInfo, proxyChannel(0, primary, "Home", true), proxyChannel(1, secondary, "Friends", true), longFast, mqttConfigFrame("a"),
				myInfo, proxyChannel(0, primary, "Work", true), longFast,
			},
			wantNone: true, wantNames: []string{"Work"},
		},
		"answers of another node don't count": {
			frames: []*generated.FromRadio{
				myInfo, proxyChannel(0, primary, "Home", true), longFast, mqttConfigFrame("a"),
				adminResponse(t, &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetModuleConfigResponse{
					GetModuleConfigResponse: mqttConfigFrame("other").GetModuleConfig(),
				}}),
				adminResponse(t, &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetChannelResponse{
					GetChannelResponse: proxyChannel(1, secondary, "Theirs", true).GetChannel(),
				}}),
			},
			wantAddress: "a", wantNames: []string{"Home"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			codec := newTestCodec(t)
			_, id, err := codec.EncodeWantConfig()
			if err != nil {
				t.Fatalf("encode want_config: %v", err)
			}
			for _, wire := range tt.frames {
				if frame := decodeWire(t, codec, wire); frame.MQTTProxySetup != nil {
					t.Fatal("the setup came before the download was complete")
				}
			}
			frame := decodeWire(t, codec, wireConfigComplete(id))
			setup := frame.MQTTProxySetup
			if setup == nil {
				t.Fatal("no setup")
			}
			if setup.NodeNum != 1 {
				t.Errorf("node number: got %d, want 1", setup.NodeNum)
			}
			if (setup.Config == nil) != tt.wantNone || setup.Config.GetAddress() != tt.wantAddress {
				t.Errorf("config: %v", setup.Config)
			}
			if !slices.Equal(setup.DownlinkChannels, tt.wantNames) {
				t.Errorf("channels: got %q, want %q", setup.DownlinkChannels, tt.wantNames)
			}
		})
	}
}

func TestMQTTProxySetupNeedsTheLastRequest(t *testing.T) {
	codec := newTestCodec(t)
	_, stale, err := codec.EncodeWantConfig()
	if err != nil {
		t.Fatalf("encode want_config: %v", err)
	}
	if _, _, err := codec.EncodeWantConfig(); err != nil {
		t.Fatalf("encode want_config: %v", err)
	}
	decodeWire(t, codec, mqttConfigFrame("a"))
	if frame := decodeWire(t, codec, wireConfigComplete(stale)); frame.MQTTProxySetup != nil {
		t.Fatalf("an old request gave a setup: %+v", frame.MQTTProxySetup)
	}
}

func proxyMessage(topic string, size int) *generated.MqttClientProxyMessage {
	return &generated.MqttClientProxyMessage{
		Topic:          topic,
		PayloadVariant: &generated.MqttClientProxyMessage_Data{Data: make([]byte, size)},
	}
}

func TestEncodeMQTTProxyLimits(t *testing.T) {
	const (
		maxTopic   = 59
		maxPayload = 435
	)
	text := &generated.MqttClientProxyMessage{
		Topic:          "t",
		PayloadVariant: &generated.MqttClientProxyMessage_Text{Text: strings.Repeat("a", maxPayload+1)},
	}
	tests := map[string]struct {
		message *generated.MqttClientProxyMessage
		want    error
	}{
		"largest":       {message: proxyMessage(strings.Repeat("t", maxTopic), maxPayload)},
		"long topic":    {message: proxyMessage(strings.Repeat("t", maxTopic+1), 1), want: ErrMQTTProxyTooLarge},
		"large payload": {message: proxyMessage("t", maxPayload+1), want: ErrMQTTProxyTooLarge},
		"large text":    {message: text, want: ErrMQTTProxyTooLarge},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			payload, err := newTestCodec(t).EncodeMQTTProxy(tt.message)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			var wire generated.ToRadio
			if err := proto.Unmarshal(payload, &wire); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !proto.Equal(wire.GetMqttClientProxyMessage(), tt.message) {
				t.Fatalf("got %v", wire.GetMqttClientProxyMessage())
			}
		})
	}
}

// startProxyNode runs a service on a scripted node.
func startProxyNode(t *testing.T, node *radiotest.Node) *Service {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	service := NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t))
	service.Start(ctx)
	t.Cleanup(func() {
		cancel()
		synctest.Wait()
		messageBus.Close()
	})

	return service
}

// currentLink is what the setup of the current connection carries.
func currentLink(service *Service) LinkID { return LinkID(service.linkNow().number) }

// sendProxy sends a message to the current connection in the background and
// returns where its result comes.
func sendProxy(ctx context.Context, service *Service) <-chan error {
	return sendProxyTo(ctx, service, currentLink(service))
}

func sendProxyTo(ctx context.Context, service *Service, link LinkID) <-chan error {
	done := make(chan error, 1)
	go func() { done <- service.SendMQTTProxy(ctx, link, proxyMessage("t", 1)) }()

	return done
}

// proxyResult takes the result of a send which must have ended by now. Waiting
// for it would go on for ever, as the service's timers keep the time running.
func proxyResult(t *testing.T, done <-chan error) error {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-done:
		return err
	default:
		t.Fatal("the send is still waiting")

		return nil
	}
}

func expectProxyMessages(t *testing.T, node *radiotest.Node, want int) {
	t.Helper()
	synctest.Wait()
	if got := len(node.ProxyMessages()); got != want {
		t.Fatalf("the node got %d messages, want %d", got, want)
	}
}

func TestSendMQTTProxyWaitsForDownload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		node.Hold()
		service := startProxyNode(t, node)
		synctest.Wait()

		done := sendProxy(t.Context(), service)
		ctx, cancel := context.WithCancel(t.Context())
		canceled := sendProxy(ctx, service)
		expectProxyMessages(t, node, 0)
		cancel()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled send: %v", err)
		}

		node.Release()
		if err := <-done; err != nil {
			t.Fatalf("send: %v", err)
		}
		expectProxyMessages(t, node, 1)
	})
}

// A message of a lost connection is refused at any time, while one of the next
// waits for its download.
func TestSendMQTTProxyKeepsToItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		service := startProxyNode(t, node)
		synctest.Wait()
		old := currentLink(service)

		node.Hold()
		node.Drop()
		synctest.Wait()
		expectNotConnected(t, proxyResult(t, sendProxyTo(t.Context(), service, old))) // between the connections
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		next := currentLink(service)
		if next == old {
			t.Fatal("the next connection has the same identity")
		}
		expectNotConnected(t, proxyResult(t, sendProxyTo(t.Context(), service, old))) // during the download
		done := sendProxyTo(t.Context(), service, next)
		expectProxyMessages(t, node, 0)
		node.Release()
		if err := proxyResult(t, done); err != nil {
			t.Fatalf("send: %v", err)
		}
		expectNotConnected(t, proxyResult(t, sendProxyTo(t.Context(), service, old))) // after it
		expectProxyMessages(t, node, 1)
	})
}

func TestSendMQTTProxyStopsWaitingWithTheConnection(t *testing.T) {
	ends := map[string]func(node *radiotest.Node, service *Service){
		"lost":         func(node *radiotest.Node, _ *Service) { node.Drop() },
		"disconnected": func(_ *radiotest.Node, service *Service) { service.Disconnect() },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := radiotest.NewNode("Home")
				node.Hold()
				service := startProxyNode(t, node)
				synctest.Wait()
				done := sendProxy(t.Context(), service)
				synctest.Wait()

				// No time passes until the result has to be there.
				end(node, service)
				expectNotConnected(t, proxyResult(t, done))
				expectProxyMessages(t, node, 0)
			})
		})
	}
}

func TestSendMQTTProxyAfterDisconnectAndConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		service := startProxyNode(t, node)
		synctest.Wait()
		old := currentLink(service)

		service.Disconnect()
		service.Connect(nil)
		// Before the loop has ended the old link.
		expectNotConnected(t, <-sendProxyTo(t.Context(), service, old))
		synctest.Wait()
		expectNotConnected(t, <-sendProxyTo(t.Context(), service, old))
		if err := <-sendProxy(t.Context(), service); err != nil {
			t.Fatalf("send: %v", err)
		}
		expectProxyMessages(t, node, 1)
	})
}

func TestSendMQTTProxyWithoutAConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		service := startProxyNode(t, node)
		expectNotConnected(t, <-sendProxyTo(t.Context(), service, 0))
		expectProxyMessages(t, node, 0)
	})
}

func TestMQTTProxySetupNamesItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		frames := messageBus.Subscribe(bus.TopicRadioFrom)
		service := NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t))
		service.Start(ctx)
		defer func() {
			cancel()
			synctest.Wait()
			messageBus.Close()
		}()
		nextSetup := func() *MQTTProxySetup {
			for raw := range frames {
				if frame, _ := raw.(DecodedFrame); frame.MQTTProxySetup != nil {
					return frame.MQTTProxySetup
				}
			}

			return nil
		}

		first := nextSetup().Link
		// A download on the same connection, after a reboot.
		node.Reboot()
		if again := nextSetup().Link; again != first {
			t.Fatalf("after a reboot: got %d, want %d", again, first)
		}
		node.Drop()
		second := nextSetup().Link
		if second == first {
			t.Fatalf("both connections are %d", first)
		}
		if err := <-sendProxyTo(t.Context(), service, second); err != nil {
			t.Fatalf("send: %v", err)
		}
		expectNotConnected(t, <-sendProxyTo(t.Context(), service, first))
	})
}

func TestSendMQTTProxyWaitsAfterReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		service := startProxyNode(t, node)
		synctest.Wait()
		first := node.Requests()[0]

		node.Hold()
		node.Reboot()
		synctest.Wait()
		done := sendProxy(t.Context(), service)
		node.Send(wireConfigComplete(first))
		expectProxyMessages(t, node, 0)
		node.Release()
		if err := <-done; err != nil {
			t.Fatalf("send: %v", err)
		}
		expectProxyMessages(t, node, 1)
	})
}

func TestSendMQTTProxyAfterNumberChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home")
		service := startProxyNode(t, node)
		synctest.Wait()

		node.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 7}}})
		synctest.Wait()
		sendProxy(t.Context(), service)
		expectProxyMessages(t, node, 1)
	})
}

func TestScriptedNodeSendsItsMQTTSetup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := radiotest.NewNode("Home", "Friends")
		node.SetMQTT(mqttConfigFrame("a").GetModuleConfig().GetMqtt())
		node.SetDownlink(1)
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		frames := messageBus.Subscribe(bus.TopicRadioFrom)
		NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t)).Start(ctx)
		defer func() {
			cancel()
			synctest.Wait()
			messageBus.Close()
		}()

		for raw := range frames {
			frame, _ := raw.(DecodedFrame)
			if !frame.WantConfigReady {
				continue
			}
			setup := frame.MQTTProxySetup
			if setup == nil || setup.Config.GetAddress() != "a" || !slices.Equal(setup.DownlinkChannels, []string{"Friends"}) {
				t.Fatalf("setup: %+v", setup)
			}

			return
		}
	})
}

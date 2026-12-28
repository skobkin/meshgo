package app

import (
	"io"
	"log/slog"
	"sync"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type sentAdmin struct {
	to      uint32
	id      uint32
	message *generated.AdminMessage
}

// settingsNode is a node which holds settings, answers reads with them and
// acknowledges writes. It ignores what is not addressed to its current number.
type settingsNode struct {
	bus    bus.MessageBus
	num    uint32
	lastID uint32
	sent   []sentAdmin

	configs  map[generated.AdminMessage_ConfigType]*generated.Config
	modules  map[generated.AdminMessage_ModuleConfigType]*generated.ModuleConfig
	owner    *generated.User
	ringtone string
	canned   string
	channels []*generated.Channel

	// sendErr may fail a message before the node sees it.
	sendErr func(*generated.AdminMessage) error
	// hook may answer a message instead of the node; it reports whether it has.
	hook func(sentAdmin) bool
	// storeWrites keeps what is written, to be read back.
	storeWrites bool
	// onResolve runs after a number has been resolved.
	onResolve func()

	// replaced is the number of another device which has taken over, and
	// unidentified is set while a new connection has not told who it leads to.
	replaced     uint32
	unidentified bool

	// As the radio service keeps them for one connection.
	mu      sync.Mutex
	former  map[uint32]bool
	current uint32
	stale   bool
	reloads int
}

func newSettingsNode(t *testing.T) (*NodeSettingsService, *settingsNode) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	t.Cleanup(messageBus.Close)
	node := &settingsNode{
		bus:     messageBus,
		num:     1,
		configs: make(map[generated.AdminMessage_ConfigType]*generated.Config),
		modules: make(map[generated.AdminMessage_ModuleConfigType]*generated.ModuleConfig),
		owner:   &generated.User{},

		ringtone: "ring",
		canned:   "canned",
	}
	for index := range NodeChannelMaxSlots {
		node.channels = append(node.channels, &generated.Channel{Index: int32(index)}) //nolint:gosec // a slot number
	}
	service := NewNodeSettingsService(messageBus, node, func() (busmsg.ConnectionStatus, bool) {
		return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
	}, logger)
	service.Start(t.Context())

	return service, node
}

func (n *settingsNode) RequestFullConfig() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.reloads++
	n.stale = false
}

func (n *settingsNode) RequestStaleChannels() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stale {
		n.reloads++
		n.stale = false
	}
}

func (n *settingsNode) reloadCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.reloads
}

func (n *settingsNode) ResolveLocalNode(num uint32) uint32 {
	n.mu.Lock()
	resolved := num
	if n.former[num] {
		resolved = n.current
	}
	n.mu.Unlock()
	if hook := n.onResolve; hook != nil {
		n.onResolve = nil
		hook()
	}

	return resolved
}

// reconnect drops the connection and establishes it again.
func (n *settingsNode) reconnect() {
	n.mu.Lock()
	n.former, n.stale = nil, false
	n.mu.Unlock()
	n.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	n.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
}

// check refuses what the radio service would refuse.
func (n *settingsNode) check(localNodeID string) error {
	if localNodeID == "" {
		return nil
	}
	num, err := parseNodeID(localNodeID)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.former[num] {
		num = n.current
	}
	connected := n.num
	if n.replaced != 0 {
		connected = n.replaced
	}
	switch {
	case n.unidentified:
		return radio.ErrNodeUnknown
	case num != connected:
		return radio.ErrNodeChanged
	default:
		return nil
	}
}

func (n *settingsNode) SendAdmin(to, _ uint32, _ bool, payload *generated.AdminMessage, localNodeID string) (string, error) {
	if err := n.check(localNodeID); err != nil {
		return "", err
	}
	if n.sendErr != nil {
		if err := n.sendErr(payload); err != nil {
			return "", err
		}
	}
	n.lastID++
	sent := sentAdmin{to: to, id: n.lastID, message: proto.Clone(payload).(*generated.AdminMessage)}
	n.sent = append(n.sent, sent)
	id := stringFromUint32(sent.id)
	if n.hook != nil && n.hook(sent) {
		return id, nil
	}
	if to != n.num {
		return id, nil
	}
	n.answer(sent)

	return id, nil
}

func (n *settingsNode) answer(sent sentAdmin) {
	var response *generated.AdminMessage
	switch request := sent.message.GetPayloadVariant().(type) {
	case *generated.AdminMessage_GetConfigRequest:
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetConfigResponse{
			GetConfigResponse: n.configs[request.GetConfigRequest],
		}}
	case *generated.AdminMessage_GetModuleConfigRequest:
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetModuleConfigResponse{
			GetModuleConfigResponse: n.modules[request.GetModuleConfigRequest],
		}}
	case *generated.AdminMessage_GetOwnerRequest:
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetOwnerResponse{GetOwnerResponse: n.owner}}
	case *generated.AdminMessage_GetChannelRequest:
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetChannelResponse{
			GetChannelResponse: n.channels[request.GetChannelRequest-1],
		}}
	case *generated.AdminMessage_GetRingtoneRequest:
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetRingtoneResponse{GetRingtoneResponse: n.ringtone}}
	case *generated.AdminMessage_GetCannedMessageModuleMessagesRequest:
		response = &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetCannedMessageModuleMessagesResponse{
			GetCannedMessageModuleMessagesResponse: n.canned,
		}}
	default:
		if n.storeWrites {
			n.store(sent.message)
		}
		n.status(sent.id, domain.MessageStatusAcked)

		return
	}
	publishAdminReply(n.bus, n.num, sent.id, response)
}

// store keeps a written section or owner in place of the one which the node has.
func (n *settingsNode) store(message *generated.AdminMessage) {
	switch write := message.GetPayloadVariant().(type) {
	case *generated.AdminMessage_SetRingtoneMessage:
		n.ringtone = write.SetRingtoneMessage
	case *generated.AdminMessage_SetCannedMessageModuleMessages:
		n.canned = write.SetCannedMessageModuleMessages
	case *generated.AdminMessage_SetChannel:
		n.channels[write.SetChannel.GetIndex()] = write.SetChannel
	}
	if owner := message.GetSetOwner(); owner != nil {
		n.owner = owner
	}
	if config := message.GetSetConfig(); config != nil {
		for kind, held := range n.configs {
			if sameVariant(held, config) {
				n.configs[kind] = config
			}
		}
	}
	if config := message.GetSetModuleConfig(); config != nil {
		for kind, held := range n.modules {
			if sameVariant(held, config) {
				n.modules[kind] = config
			}
		}
	}
}

// sameVariant reports whether two configs hold the same section.
func sameVariant(a, b proto.Message) bool {
	variant := func(message proto.Message) protoreflect.FieldDescriptor {
		reflected := message.ProtoReflect()

		return reflected.WhichOneof(reflected.Descriptor().Oneofs().ByName("payload_variant"))
	}

	return variant(a) == variant(b)
}

func (n *settingsNode) status(id uint32, status domain.MessageStatus) {
	n.bus.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{DeviceMessageID: stringFromUint32(id), Status: status})
}

// renumber changes the node's number from 1 to 2 and tells it.
func (n *settingsNode) renumber() {
	n.mu.Lock()
	n.former, n.current, n.stale = map[uint32]bool{1: true}, 2, true
	n.mu.Unlock()
	n.num = 2
	n.bus.Publish(bus.TopicLocalNode, busmsg.LocalNodeInfo{NodeNum: 2, PreviousNum: 1})
}

// written returns the messages which change something.
func (n *settingsNode) written() []sentAdmin {
	var out []sentAdmin
	for _, sent := range n.sent {
		switch sent.message.GetPayloadVariant().(type) {
		case *generated.AdminMessage_GetConfigRequest, *generated.AdminMessage_GetModuleConfigRequest,
			*generated.AdminMessage_GetOwnerRequest, *generated.AdminMessage_GetChannelRequest,
			*generated.AdminMessage_GetRingtoneRequest, *generated.AdminMessage_GetCannedMessageModuleMessagesRequest:
		default:
			out = append(out, sent)
		}
	}

	return out
}

// filled returns a message with every field of its schema set, and with a field
// which the schema doesn't have, in it and in every message inside it.
func filled[M proto.Message](message M) M {
	fill(message.ProtoReflect())

	return message
}

func fill(message protoreflect.Message) {
	fields := message.Descriptor().Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		switch {
		case field.IsList():
			list := message.Mutable(field).List()
			if field.Kind() == protoreflect.MessageKind {
				element := list.NewElement()
				fill(element.Message())
				list.Append(element)
			} else {
				list.Append(filledScalar(field))
			}
		case field.Kind() == protoreflect.MessageKind:
			fill(message.Mutable(field).Message())
		default:
			message.Set(field, filledScalar(field))
		}
	}
	unknown := protowire.AppendTag(nil, 1000, protowire.VarintType)
	message.SetUnknown(protowire.AppendVarint(unknown, 7))
}

func filledScalar(field protoreflect.FieldDescriptor) protoreflect.Value {
	switch field.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.EnumKind:
		values := field.Enum().Values()

		return protoreflect.ValueOfEnum(values.Get(values.Len() - 1).Number())
	case protoreflect.StringKind:
		return protoreflect.ValueOfString("x")
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte{1})
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(1)
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(1)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(1)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(1)
	default:
		panic("unexpected kind " + field.Kind().String())
	}
}

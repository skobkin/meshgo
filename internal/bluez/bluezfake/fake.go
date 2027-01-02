//go:build linux

// Package bluezfake runs a fake BlueZ on a private D-Bus daemon for tests.
package bluezfake

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	busName       = "org.bluez"
	adapterPath   = dbus.ObjectPath("/org/bluez/hci0")
	adapterIface  = "org.bluez.Adapter1"
	deviceIface   = "org.bluez.Device1"
	serviceIface  = "org.bluez.GattService1"
	charIface     = "org.bluez.GattCharacteristic1"
	propsIface    = "org.freedesktop.DBus.Properties"
	objectManager = "org.freedesktop.DBus.ObjectManager"
)

// Reasons for a disconnect as BlueZ reports them.
const (
	ReasonRemote  = "org.bluez.Reason.Remote"
	ReasonTimeout = "org.bluez.Reason.Timeout"
)

// UUIDs are the UUIDs of the Meshtastic service.
var UUIDs = struct{ Service, ToRadio, FromRadio, FromNum string }{
	Service:   "6ba1b218-15a8-461f-9fa8-5dcae273eafd",
	ToRadio:   "f75c76d2-129e-4dad-a1dd-7866124401e7",
	FromRadio: "2c55e69e-4993-11ed-b878-0242ac120002",
	FromNum:   "ed9da18c-a800-4f66-a670-aa7547e34453",
}

type props = map[string]dbus.Variant

// Service is a running fake BlueZ. It starts with one adapter.
type Service struct {
	conn *dbus.Conn
	// closed is set when the test ends, from when on nobody listens.
	closed atomic.Bool

	mu      sync.Mutex
	objects map[dbus.ObjectPath]map[string]props
	nodes   map[dbus.ObjectPath]*Node
	calls   map[string]int

	discovering map[discovery]bool // which clients have started a discovery
	refusals    int                // how many more discoveries to refuse
	unanswered  chan *dbus.Error   // StartDiscovery waits for its reply from here
	starting    map[discovery]bool // which of them still wait for one
	stateReads  map[dbus.ObjectPath]func() *dbus.Error
	release     chan struct{}                     // closed when the test ends
	silent      map[dbus.ObjectPath]chan struct{} // closed to fail the held calls
	agents      map[dbus.Sender]agent
}

type discovery struct {
	client  dbus.Sender
	adapter dbus.ObjectPath
}

// Node is a fake Meshtastic node. Set the exported fields before AddNode.
type Node struct {
	Address string
	Name    string
	// NoName nodes haven't told their name, so BlueZ has only an alias made of the
	// address.
	NoName bool
	// RSSI is the signal strength BlueZ knows at first, none if 0.
	RSSI int16
	// UUIDs are the advertised services, Meshtastic if nil.
	UUIDs []string
	// Adapter is the ID of the adapter which sees the node, hci0 if empty.
	Adapter string
	// Hidden nodes are announced only while discovery is running.
	Hidden bool
	// Unreachable nodes are never announced.
	Unreachable bool
	// ConnectHangs makes Connect wait until it is aborted by Disconnect.
	ConnectHangs bool
	// DisconnectDelay is how long BlueZ waits before it disconnects.
	DisconnectDelay time.Duration
	// WriteDelay is how long a write takes.
	WriteDelay time.Duration
	// Refuse makes the node refuse to give access to its data.
	Refuse bool
	// LostBeforeServices makes the connection time out right after it is made.
	LostBeforeServices bool
	// LostWhileReading makes the connection time out while FromRadio is read. As in
	// BlueZ, the read fails before the reason is reported.
	LostWhileReading bool
	// ReadNotSupported makes reads fail like BlueZ reports ATT Request Not
	// Supported.
	ReadNotSupported bool
	// ReadBusy makes reads fail as they do while BlueZ still runs an earlier one.
	ReadBusy bool
	// DropsAfterBusy makes the node disconnect shortly after such an answer, with
	// DropReason.
	DropsAfterBusy bool
	DropReason     string
	// OnWrite returns the frames the node sends in reply to a write.
	OnWrite func(payload []byte) [][]byte

	NodePairing

	path    dbus.ObjectPath
	pending [][]byte
	abort   chan struct{}
	closing bool // BlueZ is going to close the connection
}

// RequireDaemon skips the test if there is no dbus-daemon. In CI it must exist.
func RequireDaemon(t testing.TB) string {
	t.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("dbus-daemon is required in CI")
		}
		t.Skip("dbus-daemon is not installed")
	}

	return path
}

// StartBus starts a private D-Bus daemon and makes it the system bus of the test.
func StartBus(t testing.TB) {
	t.Helper()
	daemonPath := RequireDaemon(t)
	// A killed daemon leaves its socket behind, so it gets a directory of its own.
	// The path of t.TempDir can be too long for a socket.
	dir, err := os.MkdirTemp("", "bluezfake")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// #nosec G204 -- the path comes from LookPath with a constant name.
	daemon := exec.Command(daemonPath, "--session", "--nofork", "--print-address=1", "--address=unix:tmpdir="+dir)
	stdout, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = daemon.Process.Kill()
		_ = daemon.Wait()
	})
	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read the address of dbus-daemon: %v", err)
	}
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", strings.TrimSpace(address))
}

// Start starts a private bus with a fake BlueZ on it.
func Start(t testing.TB) *Service {
	t.Helper()
	StartBus(t)
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Fatal(err)
	}

	service := &Service{
		conn:    conn,
		objects: make(map[dbus.ObjectPath]map[string]props),
		nodes:   make(map[dbus.ObjectPath]*Node),
		calls:   make(map[string]int),
		agents:  make(map[dbus.Sender]agent),

		discovering: make(map[discovery]bool),
		starting:    make(map[discovery]bool),
		stateReads:  make(map[dbus.ObjectPath]func() *dbus.Error),
		release:     make(chan struct{}),
		silent:      make(map[dbus.ObjectPath]chan struct{}),
	}
	t.Cleanup(func() {
		service.closed.Store(true)
		close(service.release)
		_ = conn.Close()
	})
	service.must(conn.Export(managerMethods{service}, "/", objectManager))
	service.must(conn.Export(agentManagerMethods{service}, "/org/bluez", "org.bluez.AgentManager1"))
	service.addAdapter(adapterPath, "00:00:00:00:00:01")
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("claim %s: %v %v", busName, reply, err)
	}

	return service
}

// Stop makes BlueZ disappear from the bus.
func (s *Service) Stop() {
	_, err := s.conn.ReleaseName(busName)
	s.must(err)
}

// AddAdapter adds another adapter which is turned on, for example "hci1".
func (s *Service) AddAdapter(id string) {
	s.addAdapter(dbus.ObjectPath("/org/bluez/"+id), "00:00:00:00:00:02")
}

func (s *Service) addAdapter(path dbus.ObjectPath, address string) {
	s.addObject(path, adapterIface, props{
		"Address": dbus.MakeVariant(address),
		"Alias":   dbus.MakeVariant("fake adapter"),
		"Powered": dbus.MakeVariant(true),
	}, adapterMethods{s, path})
}

// RefuseDiscovery makes the next calls of StartDiscovery fail as they do while
// BlueZ is busy.
func (s *Service) RefuseDiscovery(times int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusals = times
}

// LeaveDiscoveryUnanswered makes StartDiscovery search without ever replying, as
// BlueZ does if another client asks for a discovery meanwhile.
func (s *Service) LeaveDiscoveryUnanswered() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unanswered = make(chan *dbus.Error, 1)
}

// AnswerDiscovery replies to the StartDiscovery which was left unanswered. Later
// ones are answered at once.
func (s *Service) AnswerDiscovery() {
	s.answer(nil)
}

// AbandonDiscovery ends the unanswered call as the bus does when BlueZ exits.
func (s *Service) AbandonDiscovery() {
	s.answer(dbus.NewError("org.freedesktop.DBus.Error.NoReply", []any{"the name owner left the bus"}))
}

func (s *Service) answer(reply *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.starting)
	s.unanswered <- reply
	s.unanswered = nil
}

// ResumeDiscovery reports that the interrupted discovery runs again.
func (s *Service) ResumeDiscovery() {
	s.setProperty(adapterPath, adapterIface, "Discovering", true)
}

// Change changes a property of the node, if BlueZ knows it.
func (s *Service) Change(node *Node, name string, value any) {
	s.setProperty(node.path, deviceIface, name, value)
}

// Invalidate removes properties of the node, as BlueZ does with RSSI when the
// discovery ends.
func (s *Service) Invalidate(node *Node, names ...string) {
	s.mu.Lock()
	object := s.objects[node.path]
	if object == nil {
		s.mu.Unlock()

		return
	}
	for _, name := range names {
		delete(object[deviceIface], name)
	}
	s.mu.Unlock()
	s.must(s.conn.Emit(node.path, propsIface+".PropertiesChanged", deviceIface, props{}, names))
}

// SetSilently changes a property of the node without a signal.
func (s *Service) SetSilently(node *Node, name string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if object := s.objects[node.path]; object != nil {
		object[deviceIface][name] = dbus.MakeVariant(value)
	}
}

// RemoveSilently removes the node without any signal.
func (s *Service) RemoveSilently(node *Node) {
	s.mu.Lock()
	delete(s.objects, node.path)
	s.mu.Unlock()
	for _, iface := range []string{deviceIface, propsIface} {
		s.must(s.conn.Export(nil, node.path, iface))
	}
}

// OnStateRead calls read before each reply about the properties of the node. It
// may block, and an error it returns is the reply. Nil removes it.
func (s *Service) OnStateRead(node *Node, read func() *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stateReads[node.path] = read
}

// StopAnswering leaves later reads and writes of the node unanswered, as BlueZ
// does with those which are open when it removes the device.
func (s *Service) StopAnswering(node *Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silent[node.path] = make(chan struct{})
}

// FailUnanswered fails the calls which StopAnswering held, and answers later
// ones again.
func (s *Service) FailUnanswered(node *Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.silent[node.path])
	delete(s.silent, node.path)
}

// Remove removes the node as forgetting it in the system settings does.
func (s *Service) Remove(node *Node) {
	s.removeObject(node.path)
}

// holdAnswer counts a call. If the node doesn't answer anymore, it blocks until
// the test ends or the held calls are failed, which it returns the error for. Both happen under one lock, so that a counted call is known to
// be held or not.
func (s *Service) holdAnswer(method string, node *Node) *dbus.Error {
	s.mu.Lock()
	s.calls[method]++
	failed := s.silent[node.path]
	s.mu.Unlock()
	if failed == nil {
		return nil
	}
	select {
	case <-failed:
		return bluezError("Failed", "Operation failed with ATT error: 0x0e")
	case <-s.release:
		return nil
	}
}

// Discovering returns how many discoveries are running.
func (s *Service) Discovering() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.discovering)
}

// AddNode adds a node. Unless it is hidden or unreachable, BlueZ knows it at once.
func (s *Service) AddNode(node *Node) {
	node.path = node.adapterPath() + dbus.ObjectPath("/dev_"+strings.ReplaceAll(node.Address, ":", "_"))
	node.abort = make(chan struct{})
	s.mu.Lock()
	s.nodes[node.path] = node
	announce := !node.Unreachable && (!node.Hidden || s.isDiscovering(node.adapterPath()))
	s.mu.Unlock()
	if announce {
		s.announce(node)
	}
}

// SetPowered turns the adapter on or off. Turning it off drops connections.
func (s *Service) SetPowered(on bool) {
	s.setProperty(adapterPath, adapterIface, "Powered", on)
}

// InterruptDiscovery reports the end of the discovery although clients haven't
// stopped it, as BlueZ does while it connects to a device.
func (s *Service) InterruptDiscovery() {
	s.setProperty(adapterPath, adapterIface, "Discovering", false)
}

// RemoveAdapter removes the only adapter.
func (s *Service) RemoveAdapter() {
	s.removeObject(adapterPath)
}

// Drop disconnects the node from its side.
func (s *Service) Drop(node *Node) {
	s.DropFor(node, ReasonRemote)
}

// DropFor disconnects the node with the given reason. BlueZ before 5.83 doesn't
// report reasons, which an empty one stands for.
func (s *Service) DropFor(node *Node, reason string) {
	if reason != "" {
		s.must(s.conn.Emit(node.path, deviceIface+".Disconnected", reason, "message"))
	}
	s.disconnect(node)
}

// Queue gives the node frames to send and notifies about them.
func (s *Service) Queue(node *Node, frames ...[]byte) {
	s.mu.Lock()
	node.pending = append(node.pending, frames...)
	s.mu.Unlock()
	s.setProperty(node.char(fromNumChar), charIface, "Value", []byte{1, 0, 0, 0})
}

// Calls returns how many times a method was called, for example "Connect".
func (s *Service) Calls(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.calls[method]
}

// Flag returns a boolean property of the node, false if BlueZ doesn't know it.
func (s *Service) Flag(node *Node, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, _ := s.objects[node.path][deviceIface][name].Value().(bool)

	return value
}

// Known reports whether BlueZ has an object for the node.
func (s *Service) Known(node *Node) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.objects[node.path] != nil
}

// must panics on an error, unless the test has ended while a method was running.
func (s *Service) must(err error) {
	if err != nil && !s.closed.Load() {
		panic(fmt.Sprintf("fake BlueZ: %v", err))
	}
}

func (s *Service) count(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[method]++
}

func (s *Service) announce(node *Node) {
	uuids := node.UUIDs
	if uuids == nil {
		uuids = []string{UUIDs.Service}
	}
	device := props{
		"Address":          dbus.MakeVariant(node.Address),
		"AddressType":      dbus.MakeVariant("random"),
		"Alias":            dbus.MakeVariant(node.Name),
		"UUIDs":            dbus.MakeVariant(uuids),
		"Connected":        dbus.MakeVariant(false),
		"Paired":           dbus.MakeVariant(node.paired()),
		"Bonded":           dbus.MakeVariant(node.paired()),
		"ServicesResolved": dbus.MakeVariant(false),
	}
	if node.NoName {
		device["Alias"] = dbus.MakeVariant(strings.ReplaceAll(node.Address, ":", "-"))
	} else {
		device["Name"] = dbus.MakeVariant(node.Name)
	}
	if node.RSSI != 0 {
		device["RSSI"] = dbus.MakeVariant(node.RSSI)
	}
	s.addObject(node.path, deviceIface, device, deviceMethods{s, node})
}

// isDiscovering needs the lock.
func (s *Service) isDiscovering(adapter dbus.ObjectPath) bool {
	for running := range s.discovering {
		if running.adapter == adapter {
			return true
		}
	}

	return false
}

func (s *Service) addObject(path dbus.ObjectPath, iface string, properties props, methods any) {
	s.mu.Lock()
	if s.objects[path] != nil {
		s.mu.Unlock()

		return
	}
	s.objects[path] = map[string]props{iface: properties}
	// The stored map may change while the signal below is encoded.
	announced := copyProps(properties)
	s.mu.Unlock()
	if methods != nil {
		s.must(s.conn.Export(methods, path, iface))
	}
	s.must(s.conn.Export(propertyMethods{s, path}, path, propsIface))
	s.must(s.conn.Emit("/", objectManager+".InterfacesAdded", path, map[string]props{iface: announced}))
}

func (s *Service) removeObject(path dbus.ObjectPath) {
	s.mu.Lock()
	var interfaces []string
	for iface := range s.objects[path] {
		interfaces = append(interfaces, iface)
	}
	delete(s.objects, path)
	var children []dbus.ObjectPath
	for other := range s.objects {
		if strings.HasPrefix(string(other), string(path)+"/") {
			children = append(children, other)
		}
	}
	s.mu.Unlock()
	for _, child := range children {
		s.removeObject(child)
	}
	if interfaces == nil {
		return
	}
	for _, iface := range append(interfaces, propsIface) {
		s.must(s.conn.Export(nil, path, iface))
	}
	s.must(s.conn.Emit("/", objectManager+".InterfacesRemoved", path, interfaces))
}

func (s *Service) setProperty(path dbus.ObjectPath, iface, name string, value any) {
	s.mu.Lock()
	object := s.objects[path]
	if object == nil {
		s.mu.Unlock()

		return
	}
	object[iface][name] = dbus.MakeVariant(value)
	s.mu.Unlock()
	s.must(s.conn.Emit(path, propsIface+".PropertiesChanged", iface, props{name: dbus.MakeVariant(value)}, []string{}))
}

const (
	toRadioChar   = "char0001"
	fromRadioChar = "char0002"
	fromNumChar   = "char0003"
)

func (n *Node) adapterPath() dbus.ObjectPath {
	if n.Adapter == "" {
		return adapterPath
	}

	return dbus.ObjectPath("/org/bluez/" + n.Adapter)
}

func (n *Node) service() dbus.ObjectPath { return n.path + "/service0001" }

func (n *Node) char(name string) dbus.ObjectPath {
	return n.service() + "/" + dbus.ObjectPath(name)
}

func (s *Service) connect(node *Node) {
	s.setProperty(node.path, deviceIface, "Connected", true)
	if node.LostBeforeServices {
		time.AfterFunc(50*time.Millisecond, func() { s.DropFor(node, ReasonTimeout) })

		return
	}
	s.addObject(node.service(), serviceIface, props{
		"UUID":   dbus.MakeVariant(UUIDs.Service),
		"Device": dbus.MakeVariant(node.path),
	}, nil)
	for name, uuid := range map[string]string{
		toRadioChar: UUIDs.ToRadio, fromRadioChar: UUIDs.FromRadio, fromNumChar: UUIDs.FromNum,
	} {
		s.addObject(node.char(name), charIface, props{
			"UUID":    dbus.MakeVariant(uuid),
			"Service": dbus.MakeVariant(node.service()),
		}, charMethods{s, node, name})
	}
	s.setProperty(node.path, deviceIface, "ServicesResolved", true)
}

func (s *Service) disconnect(node *Node) {
	s.mu.Lock()
	close(node.abort)
	node.abort = make(chan struct{})
	node.closing = false
	s.mu.Unlock()
	s.setProperty(node.path, deviceIface, "ServicesResolved", false)
	s.setProperty(node.path, deviceIface, "Connected", false)
}

type managerMethods struct{ s *Service }

func (m managerMethods) GetManagedObjects() (map[dbus.ObjectPath]map[string]props, *dbus.Error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	result := make(map[dbus.ObjectPath]map[string]props)
	for path, interfaces := range m.s.objects {
		result[path] = make(map[string]props)
		for iface, properties := range interfaces {
			result[path][iface] = copyProps(properties)
		}
	}

	return result, nil
}

func copyProps(properties props) props {
	result := make(props, len(properties))
	for name, value := range properties {
		result[name] = value
	}

	return result
}

type propertyMethods struct {
	s    *Service
	path dbus.ObjectPath
}

func (m propertyMethods) GetAll(iface string) (props, *dbus.Error) {
	m.s.mu.Lock()
	read := m.s.stateReads[m.path]
	m.s.mu.Unlock()
	if read != nil && iface == deviceIface {
		if err := read(); err != nil {
			return nil, err
		}
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	properties, ok := m.s.objects[m.path][iface]
	if !ok {
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownObject", []any{"no such object"})
	}

	return copyProps(properties), nil
}

func (m propertyMethods) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	value, ok := m.s.objects[m.path][iface][name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"no such property"})
	}

	return value, nil
}

type adapterMethods struct {
	s    *Service
	path dbus.ObjectPath
}

func (m adapterMethods) SetDiscoveryFilter(_ props) *dbus.Error {
	return nil
}

func (m adapterMethods) StartDiscovery(sender dbus.Sender) *dbus.Error {
	m.s.count("StartDiscovery")
	m.s.mu.Lock()
	key := discovery{sender, m.path}
	if powered, _ := m.s.objects[m.path][adapterIface]["Powered"].Value().(bool); !powered {
		m.s.mu.Unlock()

		return bluezError("NotReady", "Resource Not Ready")
	}
	if m.s.refusals > 0 || m.s.discovering[key] {
		m.s.refusals = max(m.s.refusals-1, 0)
		m.s.mu.Unlock()

		return bluezError("InProgress", "Operation already in progress")
	}
	m.s.discovering[key] = true
	unanswered := m.s.unanswered
	m.s.starting[key] = unanswered != nil
	var found []*Node
	for _, node := range m.s.nodes {
		if !node.Unreachable && node.adapterPath() == m.path {
			found = append(found, node)
		}
	}
	m.s.mu.Unlock()
	m.s.setProperty(m.path, adapterIface, "Discovering", true)
	for _, node := range found {
		m.s.announce(node)
	}
	if unanswered != nil {
		select {
		case reply := <-unanswered:
			return reply
		case <-m.s.release:
		}
	}

	return nil
}

func (m adapterMethods) StopDiscovery(sender dbus.Sender) *dbus.Error {
	m.s.count("StopDiscovery")
	m.s.mu.Lock()
	key := discovery{sender, m.path}
	if !m.s.discovering[key] {
		m.s.mu.Unlock()

		return bluezError("Failed", "No discovery started")
	}
	if m.s.starting[key] {
		m.s.mu.Unlock()

		return bluezError("InProgress", "Operation already in progress")
	}
	delete(m.s.discovering, key)
	last := !m.s.isDiscovering(m.path)
	m.s.mu.Unlock()
	if last {
		m.s.setProperty(m.path, adapterIface, "Discovering", false)
	}

	return nil
}

type deviceMethods struct {
	s    *Service
	node *Node
}

func (m deviceMethods) Connect() *dbus.Error {
	m.s.count("Connect")
	if m.node.ConnectHangs {
		m.s.mu.Lock()
		abort := m.node.abort
		m.s.mu.Unlock()
		<-abort

		return bluezError("Failed", "le-connection-abort-by-local")
	}
	if m.node.ForgotPairing && m.node.paired() {
		return bluezError("Failed", "br-connection-key-missing")
	}
	m.s.mu.Lock()
	closing := m.node.closing
	m.s.mu.Unlock()
	if closing {
		m.s.count("Connect while closing")
	}
	m.s.connect(m.node)

	return nil
}

func (m deviceMethods) Disconnect() *dbus.Error {
	m.s.count("Disconnect")
	time.Sleep(m.node.DisconnectDelay)
	m.s.disconnect(m.node)

	return nil
}

func bluezError(name, message string) *dbus.Error {
	return dbus.NewError("org.bluez.Error."+name, []any{message})
}

type charMethods struct {
	s    *Service
	node *Node
	name string
}

func (m charMethods) check() *dbus.Error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if m.node.Refuse || (m.node.PIN != "" && !m.node.PairedWithPIN) {
		return bluezError("NotPermitted", "Not paired")
	}

	return nil
}

func (m charMethods) ReadValue(_ props) ([]byte, *dbus.Error) {
	if err := m.s.holdAnswer("ReadValue "+m.name, m.node); err != nil {
		return nil, err
	}
	if m.node.DropsOnRead {
		m.s.disconnect(m.node)

		return nil, bluezError("Failed", "Not connected")
	}
	if err := m.check(); err != nil {
		return nil, err
	}
	if m.node.ReadBusy {
		if m.node.DropsAfterBusy {
			time.AfterFunc(100*time.Millisecond, func() { m.s.DropFor(m.node, m.node.DropReason) })
		}

		return nil, bluezError("InProgress", "In Progress")
	}
	if m.node.ReadNotSupported {
		return nil, bluezError("NotSupported", "Operation is not supported")
	}
	if m.node.LostWhileReading && m.name == fromRadioChar {
		time.AfterFunc(50*time.Millisecond, func() { m.s.DropFor(m.node, ReasonTimeout) })

		return nil, bluezError("Failed", "Operation failed with ATT error: 0x0e")
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if m.name != fromRadioChar || len(m.node.pending) == 0 {
		return []byte{}, nil
	}
	frame := m.node.pending[0]
	m.node.pending = m.node.pending[1:]

	return frame, nil
}

func (m charMethods) WriteValue(value []byte, options props) *dbus.Error {
	if err := m.s.holdAnswer("WriteValue", m.node); err != nil {
		return err
	}
	time.Sleep(m.node.WriteDelay)
	if err := m.check(); err != nil {
		return err
	}
	if kind, _ := options["type"].Value().(string); m.name != toRadioChar || kind != "request" {
		return bluezError("NotSupported", "only write requests are supported")
	}
	if m.node.OnWrite != nil {
		frames := m.node.OnWrite(value)
		m.s.mu.Lock()
		m.node.pending = append(m.node.pending, frames...)
		m.s.mu.Unlock()
	}

	return nil
}

func (m charMethods) StartNotify() *dbus.Error {
	m.s.count("StartNotify")

	return m.check()
}

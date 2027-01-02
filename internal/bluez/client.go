//go:build linux

// Package bluez is a small client for BlueZ, the Linux Bluetooth service. It
// covers what finding a Meshtastic node and connecting to it need. Every operation can be
// canceled, and closing the client releases everything it holds in BlueZ.
package bluez

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	busName             = "org.bluez"
	adapterInterface    = "org.bluez.Adapter1"
	deviceInterface     = "org.bluez.Device1"
	serviceInterface    = "org.bluez.GattService1"
	characteristicIface = "org.bluez.GattCharacteristic1"

	propertiesInterface = "org.freedesktop.DBus.Properties"
	objectManager       = "org.freedesktop.DBus.ObjectManager"

	signalPropertiesChanged = propertiesInterface + ".PropertiesChanged"
	signalInterfacesAdded   = objectManager + ".InterfacesAdded"
	signalInterfacesRemoved = objectManager + ".InterfacesRemoved"
	signalDisconnected      = deviceInterface + ".Disconnected"
	signalNameOwnerChanged  = "org.freedesktop.DBus.NameOwnerChanged"
)

// These are aliases, because godbus can't store into named map types.
type (
	properties = map[string]dbus.Variant
	objects    = map[dbus.ObjectPath]map[string]properties
)

// Client is a private connection to the system bus. BlueZ ties discovery,
// notifications and pairing to the connection, so closing it stops them.
type Client struct {
	conn *dbus.Conn

	mu       sync.Mutex
	changed  chan struct{} // closed and replaced on every BlueZ signal
	handlers map[int]func(*dbus.Signal)
	nextID   int

	answerLimit time.Duration
	// watchInterval and watchLimit are for the checks of Device.Watch.
	watchInterval time.Duration
	watchLimit    time.Duration
}

// Open connects to the system bus. It doesn't check that BlueZ is running.
func Open(ctx context.Context) (*Client, error) {
	// The connection outlives ctx, which only limits opening it.
	conn, err := dbus.ConnectSystemBus(dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		return nil, fmt.Errorf("connect to the system bus: %w", err)
	}

	client := &Client{
		conn:        conn,
		changed:     make(chan struct{}),
		handlers:    make(map[int]func(*dbus.Signal)),
		answerLimit: scanAnswerLimit,

		watchInterval: watchInterval,
		watchLimit:    watchLimit,
	}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	go client.dispatch(signals)

	for _, options := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(busName)},
		{
			dbus.WithMatchSender("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"),
			dbus.WithMatchArg(0, busName),
		},
	} {
		if err := conn.AddMatchSignalContext(ctx, options...); err != nil {
			client.Close()

			return nil, fmt.Errorf("subscribe to BlueZ signals: %w", err)
		}
	}

	return client, nil
}

// Close ends the bus connection. BlueZ then drops our agent, notifications,
// discovery and an unfinished pairing, but keeps connected devices connected.
func (c *Client) Close() {
	_ = c.conn.Close()
}

func (c *Client) dispatch(signals <-chan *dbus.Signal) {
	for signal := range signals {
		c.mu.Lock()
		handlers := make([]func(*dbus.Signal), 0, len(c.handlers))
		for _, handler := range c.handlers {
			handlers = append(handlers, handler)
		}
		close(c.changed)
		c.changed = make(chan struct{})
		c.mu.Unlock()

		for _, handler := range handlers {
			handler(signal)
		}
	}
}

// handle calls handler for every signal until the returned function is called.
// The handler must not block.
func (c *Client) handle(handler func(*dbus.Signal)) (remove func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.nextID
	c.nextID++
	c.handlers[id] = handler

	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.handlers, id)
	}
}

// waitFor checks the condition now and after every BlueZ signal, until it holds,
// fails or ctx ends. Checking the current state can't miss an event.
func (c *Client) waitFor(ctx context.Context, condition func() (bool, error)) error {
	for {
		c.mu.Lock()
		changed := c.changed
		c.mu.Unlock()

		done, err := condition()
		if done || err != nil {
			return err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.conn.Context().Done():
			return ErrNotRunning
		}
	}
}

func (c *Client) call(ctx context.Context, path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	// Without the flag D-Bus tries to start BlueZ, which takes 25 s to fail on a
	// computer without Bluetooth.
	return c.conn.Object(busName, path).CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...)
}

func (c *Client) objects(ctx context.Context) (objects, error) {
	var result objects
	if err := c.call(ctx, "/", objectManager+".GetManagedObjects").Store(&result); err != nil {
		return nil, describeError("list Bluetooth devices", err)
	}

	return result, nil
}

// Adapter is a local Bluetooth adapter.
type Adapter struct {
	ID      string // for example hci0
	Name    string
	Powered bool

	path dbus.ObjectPath
}

// Adapters returns the local adapters sorted by ID.
func (c *Client) Adapters(ctx context.Context) ([]Adapter, error) {
	all, err := c.objects(ctx)
	if err != nil {
		return nil, err
	}

	var adapters []Adapter
	for path, interfaces := range all {
		props, ok := interfaces[adapterInterface]
		if !ok {
			continue
		}
		adapters = append(adapters, Adapter{
			ID:      string(path[strings.LastIndexByte(string(path), '/')+1:]),
			Name:    textProperty(props, "Alias"),
			Powered: flagProperty(props, "Powered"),
			path:    path,
		})
	}
	sort.Slice(adapters, func(i, j int) bool { return adapters[i].ID < adapters[j].ID })

	return adapters, nil
}

// Adapter returns the adapter with the given ID, or the first one that is turned
// on if the ID is empty.
func (c *Client) Adapter(ctx context.Context, id string) (Adapter, error) {
	adapters, err := c.Adapters(ctx)
	if err != nil {
		return Adapter{}, err
	}
	if len(adapters) == 0 {
		return Adapter{}, ErrNoAdapter
	}

	found := false
	for _, adapter := range adapters {
		if id != "" && adapter.ID != id {
			continue
		}
		found = true
		if adapter.Powered {
			return adapter, nil
		}
	}
	if !found {
		return Adapter{}, fmt.Errorf("%w: %s", ErrNoAdapter, id)
	}

	return Adapter{}, ErrAdapterOff
}

func textProperty(p properties, name string) string {
	value, _ := p[name].Value().(string)

	return value
}

func flagProperty(p properties, name string) bool {
	value, _ := p[name].Value().(bool)

	return value
}

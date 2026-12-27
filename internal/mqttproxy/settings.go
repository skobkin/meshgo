// Package mqttproxy relays MQTT messages between the connected node and its
// broker, for nodes which have no network of their own.
package mqttproxy

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/skobkin/meshgo/internal/radio"
)

// The defaults of the firmware.
const (
	defaultHost     = "mqtt.meshtastic.org"
	defaultUsername = "meshdev"
	defaultPassword = "large4cats"
	defaultRoot     = "msh"

	plainPort = "1883"
	tlsPort   = "8883"

	// pkiChannel stands for a channel in the topics of direct messages.
	pkiChannel = "PKI"
	wildcards  = "+#"
)

// The errors don't have the value, because an address can hold a login.
var (
	errBadAddress   = errors.New("broker address is not valid")
	errBadRootTopic = errors.New("root topic has a wildcard")
)

// brokerSettings are what a session needs to serve a node.
type brokerSettings struct {
	Address  string // host:port
	TLS      bool
	Username string
	Password string
	Filters  []string // sorted, unique
	NodeNum  uint32
}

func (s brokerSettings) equal(other brokerSettings) bool {
	return s.Address == other.Address && s.TLS == other.TLS &&
		s.Username == other.Username && s.Password == other.Password &&
		slices.Equal(s.Filters, other.Filters) && s.NodeNum == other.NodeNum
}

// requested reports whether the node wants its MQTT traffic to be relayed.
func requested(setup *radio.MQTTProxySetup) bool {
	return setup != nil && setup.Config.GetEnabled() && setup.Config.GetProxyToClientEnabled()
}

// newBrokerSettings works out where to connect and what to subscribe to. It also
// returns the effective root topic, which shows in the filters only if there are
// any, and the number of downlink channels which can't be subscribed to.
func newBrokerSettings(setup *radio.MQTTProxySetup) (settings brokerSettings, root string, skipped int, err error) {
	config := setup.Config
	settings = brokerSettings{
		Username: config.GetUsername(), Password: config.GetPassword(), NodeNum: setup.NodeNum,
	}
	address := config.GetAddress()
	if address == "" {
		address = defaultHost
		settings.Username, settings.Password = defaultUsername, defaultPassword
	}
	if settings.Address, settings.TLS, err = parseAddress(address, config.GetTlsEnabled()); err != nil {
		return brokerSettings{}, "", 0, err
	}

	root = config.GetRoot()
	if root == "" {
		root = defaultRoot
	}
	if strings.ContainsAny(root, wildcards) {
		return brokerSettings{}, "", 0, errBadRootTopic
	}
	settings.Filters, skipped = topicFilters(root, setup.DownlinkChannels)

	return settings, root, skipped, nil
}

// parseAddress splits what the user has entered as the broker's address. A scheme
// wins over the node's TLS setting.
func parseAddress(raw string, useTLS bool) (address string, tls bool, err error) {
	raw = strings.TrimSpace(raw)
	if scheme, rest, ok := strings.Cut(raw, "://"); ok {
		switch strings.ToLower(scheme) {
		case "mqtt", "tcp":
			useTLS = false
		case "mqtts", "ssl", "tls":
			useTLS = true
		default:
			return "", false, errBadAddress
		}
		raw = rest
	}

	host, port, ok := splitHostPort(raw)
	if !ok {
		return "", false, errBadAddress
	}
	if strings.EqualFold(host, defaultHost) {
		return net.JoinHostPort(defaultHost, tlsPort), true, nil
	}
	if port == "" {
		port = plainPort
		if useTLS {
			port = tlsPort
		}
	}

	return net.JoinHostPort(host, port), useTLS, nil
}

// splitHostPort splits an address whose port is optional. IPv6 needs no brackets
// without a port.
func splitHostPort(address string) (host, port string, ok bool) {
	bare := address
	if inner, ok := strings.CutPrefix(address, "["); ok {
		if inner, ok = strings.CutSuffix(inner, "]"); ok {
			bare = inner
		}
	}
	if ip, err := netip.ParseAddr(bare); err == nil {
		return ip.String(), "", true
	}
	host = address
	if strings.Contains(address, ":") {
		var err error
		if host, port, err = net.SplitHostPort(address); err != nil {
			return "", "", false
		}
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return "", "", false
		}
	}
	if host == "" || strings.ContainsAny(host, " \t\r\n/?#@[]") {
		return "", "", false
	}

	return host, port, true
}

// topicFilters returns the subscriptions for the channels with downlink enabled.
// Direct messages are received if there is at least one, as in the firmware.
func topicFilters(root string, channels []string) (filters []string, skipped int) {
	if len(channels) == 0 {
		return nil, 0
	}
	for _, name := range append(slices.Clone(channels), pkiChannel) {
		if name == "" || strings.ContainsAny(name, wildcards) {
			skipped++

			continue
		}
		filters = append(filters, root+"/2/e/"+name+"/+")
	}
	slices.Sort(filters)

	return slices.Compact(filters), skipped
}

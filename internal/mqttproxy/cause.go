package mqttproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"syscall"

	"github.com/eclipse/paho.mqtt.golang/packets"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// failureCause sorts an error of the connection to the broker.
func failureCause(err error) busmsg.MQTTProxyCause {
	var (
		lookup    *net.DNSError
		record    tls.RecordHeaderError
		network   net.Error
		operation *net.OpError
	)
	op := ""
	if errors.As(err, &operation) {
		op = operation.Op
	}
	switch {
	// Before the timeouts, as a lookup can time out too.
	case errors.As(err, &lookup):
		return busmsg.MQTTProxyCauseLookup
	case errors.Is(err, errNoAnswer), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &network) && network.Timeout():
		return busmsg.MQTTProxyCauseNoAnswer
	// A TLS alert, of either side. With TLS 1.3 the broker can send one after
	// the handshake, such as when it wants a certificate of the client.
	case op == "remote error", op == "local error":
		return busmsg.MQTTProxyCauseTLS
	case errors.Is(err, packets.ErrorRefusedBadProtocolVersion), errors.Is(err, packets.ErrorRefusedIDRejected),
		errors.Is(err, packets.ErrorRefusedServerUnavailable):
		return busmsg.MQTTProxyCauseRejected
	// What is left of a failed handshake, such as an answer which isn't TLS, or
	// none before the end, as from a port for plain MQTT. A bad record can also
	// come later.
	case errors.Is(err, errHandshake), errors.As(err, &record):
		return busmsg.MQTTProxyCauseTLS
	case errors.Is(err, errClosedByBroker), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE), isWindowsReset(err):
		return busmsg.MQTTProxyCauseClosed
	case errors.Is(err, syscall.ECONNREFUSED), isWindowsRefusal(err):
		return busmsg.MQTTProxyCauseRefused
	case op == "dial":
		return busmsg.MQTTProxyCauseUnreachable
	default:
		return busmsg.MQTTProxyCauseUnknown
	}
}

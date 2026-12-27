package mqttproxy

import (
	"net"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestFailureCauseOfWindowsErrors(t *testing.T) {
	for err, want := range map[error]busmsg.MQTTProxyCause{
		windows.WSAECONNRESET:            busmsg.MQTTProxyCauseClosed,
		windows.WSAECONNABORTED:          busmsg.MQTTProxyCauseClosed,
		windows.ERROR_NETNAME_DELETED:    busmsg.MQTTProxyCauseClosed,
		windows.WSAECONNREFUSED:          busmsg.MQTTProxyCauseRefused,
		windows.ERROR_CONNECTION_REFUSED: busmsg.MQTTProxyCauseRefused,
	} {
		if got := failureCause(&net.OpError{Op: "read", Err: err}); got != want {
			t.Errorf("%v: expected %q, got %q", err, want, got)
		}
	}
}

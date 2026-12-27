package winble

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHResultError(t *testing.T) {
	tests := []struct {
		code uint32
		want error
		text string
	}{
		{0x80650005, ErrAccessDenied, "ATT error 0x05"},
		{0x80650006, ErrRequestNotSupported, "ATT error 0x06"},
		{0x80650008, ErrAccessDenied, "ATT error 0x08"},
		{0x8065000C, ErrAccessDenied, "ATT error 0x0c"},
		{0x8065000F, ErrAccessDenied, "ATT error 0x0f"},
		{0x80650003, nil, "ATT error 0x03"},
		{0x80070005, ErrWindowsAccessDenied, "0x80070005"},
		{0x800710DF, ErrAdapterOff, "0x800710DF"},
		{0x80000013, nil, "0x80000013"},
		{0x80004005, nil, "0x80004005"},
	}
	for _, test := range tests {
		err := hresultError(test.code)
		if test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("0x%08X: got %v, want %v", test.code, err, test.want)
		}
		if test.want == nil && (errors.Is(err, ErrAccessDenied) || errors.Is(err, ErrAdapterOff) ||
			errors.Is(err, ErrDisconnected) || errors.Is(err, ErrUnreachable)) {
			t.Errorf("0x%08X: unexpected meaning: %v", test.code, err)
		}
		if !strings.Contains(err.Error(), test.text) {
			t.Errorf("0x%08X: %q lacks %q", test.code, err, test.text)
		}
		var raw HResultError
		if !errors.As(err, &raw) || uint32(raw) != test.code {
			t.Errorf("0x%08X: code is lost: %v", test.code, err)
		}
	}
}

func TestCharacteristicError(t *testing.T) {
	denied := hresultError(hresultAccessDenied)
	if errors.Is(denied, ErrAccessDenied) {
		t.Fatalf("denial by Windows offers to forget the pairing: %v", denied)
	}
	err := characteristicError(context.Background(), denied)
	if !errors.Is(err, ErrAccessDenied) || errors.Is(err, ErrWindowsAccessDenied) ||
		!strings.Contains(err.Error(), "0x80070005") {
		t.Fatalf("got %v", err)
	}
	other := errors.New("other")
	if characteristicError(context.Background(), other) != other || characteristicError(context.Background(), nil) != nil { //nolint:errorlint // Unchanged.
		t.Fatal("another error was changed")
	}
}

func TestRadioErrorNames(t *testing.T) {
	for code, want := range map[radioError]string{
		radioSuccess: "Success", radioDisabledByUser: "DisabledByUser", 9: "TransportNotSupported", 99: "error 99",
	} {
		if got := code.String(); got != want {
			t.Errorf("%d: got %q", int32(code), got)
		}
	}
}

func TestGATTError(t *testing.T) {
	code := func(value uint8) *uint8 { return &value }
	tests := []struct {
		name   string
		status gattStatus
		att    *uint8
		ok     bool
		want   error
	}{
		{name: "success", status: gattSuccess, ok: true},
		{name: "unreachable", status: gattUnreachable, want: ErrUnreachable},
		{name: "authentication", status: gattProtocolError, att: code(0x05), want: ErrAccessDenied},
		{name: "authorization", status: gattProtocolError, att: code(0x08), want: ErrAccessDenied},
		{name: "key size", status: gattProtocolError, att: code(0x0c), want: ErrAccessDenied},
		{name: "encryption", status: gattProtocolError, att: code(0x0f), want: ErrAccessDenied},
		{name: "not supported", status: gattProtocolError, att: code(0x06), want: ErrRequestNotSupported},
		{name: "other ATT", status: gattProtocolError, att: code(0x0e)},
		{name: "no ATT code", status: gattProtocolError},
		{name: "access denied", status: gattAccessDenied, want: ErrAccessDenied},
		{name: "unknown", status: 9},
	}
	for _, test := range tests {
		err := gattError(test.status, test.att)
		switch {
		case test.ok:
			if err != nil {
				t.Errorf("%s: %v", test.name, err)
			}
		case err == nil:
			t.Errorf("%s: no error", test.name)
		case test.want != nil && !errors.Is(err, test.want):
			t.Errorf("%s: got %v, want %v", test.name, err, test.want)
		case test.want == nil && errors.Is(err, ErrAccessDenied):
			t.Errorf("%s: unexpected access error: %v", test.name, err)
		}
	}
}

func TestUnpairError(t *testing.T) {
	for _, status := range []unpairStatus{unpairUnpaired, unpairAlreadyUnpaired, unpairAlreadyInProgress} {
		if err := unpairError(status); err != nil {
			t.Errorf("status %d: %v", status, err)
		}
	}
	for _, status := range []unpairStatus{unpairAccessDenied, unpairFailed, 9} {
		if unpairError(status) == nil {
			t.Errorf("status %d: no error", status)
		}
	}
}

func TestWatcherError(t *testing.T) {
	for _, code := range []radioError{radioNotAvailable, radioDisabledByUser} {
		if err := watcherError(code); !errors.Is(err, ErrAdapterOff) {
			t.Errorf("code %d: %v", code, err)
		}
	}
	for _, code := range []radioError{radioSuccess, radioDisabledByPolicy, 4} {
		if err := watcherError(code); err == nil || errors.Is(err, ErrAdapterOff) {
			t.Errorf("code %d: %v", code, err)
		}
	}
}

func TestConnectedError(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, code := range []uint32{0x8007001F, 0x8007048F, 0x80004004, 0x800704C7} {
		raw := hresultError(code)
		if errors.Is(raw, ErrUnreachable) {
			t.Errorf("0x%08X: unreachable without a connection", code)
		}
		for _, explain := range []func(context.Context, error) error{connectedError, characteristicError} {
			err := explain(context.Background(), raw)
			var kept HResultError
			if !errors.Is(err, ErrUnreachable) || !errors.As(err, &kept) || uint32(kept) != code {
				t.Errorf("0x%08X: got %v", code, err)
			}
			if err := explain(canceled, raw); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnreachable) {
				t.Errorf("0x%08X after cancel: got %v", code, err)
			}
		}
	}
	for _, err := range []error{nil, errors.New("other"), hresultError(0x80004005)} {
		if got := connectedError(context.Background(), err); got != err { //nolint:errorlint // Unchanged.
			t.Errorf("got %v, want %v", got, err)
		}
	}
}

func TestDiscoveryError(t *testing.T) {
	err := discoveryError(context.Background(), hresultError(hresultAccessDenied))
	if !errors.Is(err, ErrServiceAccessDenied) || errors.Is(err, ErrAccessDenied) ||
		errors.Is(err, ErrWindowsAccessDenied) || !strings.Contains(err.Error(), "0x80070005") {
		t.Fatalf("got %v", err)
	}
	err = discoveryError(context.Background(), hresultError(hresultNotConnected))
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}

func TestGATTDiscoveryError(t *testing.T) {
	err := gattDiscoveryError(gattAccessDenied, nil)
	if !errors.Is(err, ErrServiceAccessDenied) || errors.Is(err, ErrAccessDenied) {
		t.Fatalf("got %v", err)
	}
	if err := gattDiscoveryError(gattUnreachable, nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}

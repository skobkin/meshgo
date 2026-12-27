package winble

import (
	"slices"
	"testing"
)

func TestAddress(t *testing.T) {
	value, err := parseAddress(" aa:bb:cc:0d:ee:01 ")
	if err != nil || value != 0xAABBCC0DEE01 {
		t.Fatalf("got %X %v", value, err)
	}
	if got := formatAddress(value); got != "AA:BB:CC:0D:EE:01" {
		t.Fatalf("got %q", got)
	}
	for _, invalid := range []string{"", "AA:BB:CC:DD:EE", "AA:BB:CC:DD:EE:FF:00:11", "node"} {
		if _, err := parseAddress(invalid); err == nil {
			t.Errorf("%q was accepted", invalid)
		}
	}
}

func TestFormatUUID(t *testing.T) {
	got := formatUUID(0x6BA1B218, 0x15A8, 0x461F, [8]byte{0x9F, 0xA8, 0x5D, 0xCA, 0xE2, 0x73, 0xEA, 0xFD})
	if got != "6ba1b218-15a8-461f-9fa8-5dcae273eafd" {
		t.Fatalf("got %q", got)
	}
}

func TestAdvertisementCache(t *testing.T) {
	cache := advertisementCache{}
	cache.merge(Advertisement{Address: "A", RSSI: -50, Services: []string{"one"}})
	got := cache.merge(Advertisement{Address: "A", Name: "node", RSSI: -60, Services: []string{"one", "two"}})
	if got.Name != "node" || got.RSSI != -60 || !slices.Equal(got.Services, []string{"one", "two"}) {
		t.Fatalf("got %+v", got)
	}
	got.Services[0] = "changed"
	got = cache.merge(Advertisement{Address: "A", RSSI: -70})
	if got.Name != "node" || !slices.Equal(got.Services, []string{"one", "two"}) {
		t.Fatalf("got %+v", got)
	}
	if other := cache.merge(Advertisement{Address: "B"}); other.Name != "" || len(other.Services) != 0 {
		t.Fatalf("got %+v", other)
	}
}

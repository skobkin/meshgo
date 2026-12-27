package landiscovery

import (
	"bytes"
	"log/slog"
	"net/netip"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

const meshInstance = "Meshtastic._meshtastic._tcp.local."

var (
	firstAddr  = netip.MustParseAddr("192.168.1.10")
	secondAddr = netip.MustParseAddr("192.168.1.11")
)

func mustName(name string) dnsmessage.Name {
	return dnsmessage.MustNewName(name)
}

func ptrRecord(service, instance string) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: mustName(service), Class: dnsmessage.ClassINET, TTL: 10},
		Body:   &dnsmessage.PTRResource{PTR: mustName(instance)},
	}
}

func srvRecord(instance string, port uint16) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: mustName(instance), Class: dnsmessage.ClassINET, TTL: 10},
		Body:   &dnsmessage.SRVResource{Port: port, Target: mustName("Meshtastic.local.")},
	}
}

func txtRecord(instance string, txt ...string) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: mustName(instance), Class: dnsmessage.ClassINET, TTL: 10},
		Body:   &dnsmessage.TXTResource{TXT: txt},
	}
}

func aRecord(ip [4]byte) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: mustName("Meshtastic.local."), Class: dnsmessage.ClassINET, TTL: 10},
		Body:   &dnsmessage.AResource{A: ip},
	}
}

func packMessage(t *testing.T, msg dnsmessage.Message) []byte {
	t.Helper()
	data, err := msg.Pack()
	if err != nil {
		t.Fatalf("pack: %v", err)
	}

	return data
}

// response is what the firmware sends: the PTR answer with the rest attached.
func response(t *testing.T, answer dnsmessage.Resource, additionals ...dnsmessage.Resource) []byte {
	t.Helper()

	return packMessage(t, dnsmessage.Message{
		Header:      dnsmessage.Header{Response: true, Authoritative: true},
		Answers:     []dnsmessage.Resource{answer},
		Additionals: additionals,
	})
}

func nodeResponse(t *testing.T, id, shortName string) []byte {
	t.Helper()

	return response(t, ptrRecord(serviceName, meshInstance),
		srvRecord(meshInstance, 4403),
		txtRecord(meshInstance, "shortname="+shortName, "id="+id, "pio_env=tbeam"),
		aRecord([4]byte{10, 9, 9, 9}),
	)
}

func TestCollectorReadsNode(t *testing.T) {
	var c collector
	nodes, ask := c.add(firstAddr, nodeResponse(t, "!a1b2c3d4", "ONE"))
	// The A record says otherwise, but the sender is the node.
	want := Node{ID: "!a1b2c3d4", ShortName: "ONE", Address: firstAddr, Port: 4403, instance: "meshtastic"}
	if len(nodes) != 1 || nodes[0] != want || len(ask) != 0 {
		t.Fatalf("got %+v, ask %v", nodes, ask)
	}
}

// All Wi-Fi nodes use the same host and instance name.
func TestCollectorKeepsNodesWithEqualNamesApart(t *testing.T) {
	var c collector
	first, _ := c.add(firstAddr, nodeResponse(t, "!00000001", "ONE"))
	second, _ := c.add(secondAddr, nodeResponse(t, "!00000002", "TWO"))
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("got %+v and %+v", first, second)
	}
	if first[0].ID != "!00000001" || first[0].Address != firstAddr || second[0].ID != "!00000002" || second[0].Address != secondAddr {
		t.Fatalf("the nodes are mixed up: %+v, %+v", first[0], second[0])
	}
}

func TestCollectorAsksOnceForMissingRecords(t *testing.T) {
	var c collector
	nodes, ask := c.add(firstAddr, response(t, ptrRecord(serviceName, meshInstance)))
	if len(nodes) != 1 || nodes[0].Port != 0 || nodes[0].ID != "" {
		t.Fatalf("unexpected node from a PTR alone: %+v", nodes)
	}
	if len(ask) != 1 || ask[0].String() != meshInstance {
		t.Fatalf("unexpected follow-up: %v", ask)
	}
	if _, ask = c.add(firstAddr, response(t, ptrRecord(serviceName, meshInstance))); len(ask) != 0 {
		t.Fatalf("asked again: %v", ask)
	}
	// The answer may come in parts.
	nodes, _ = c.add(firstAddr, response(t, srvRecord(meshInstance, 4404)))
	if len(nodes) != 1 || nodes[0].Port != 4404 {
		t.Fatalf("unexpected node after SRV: %+v", nodes)
	}
	nodes, _ = c.add(firstAddr, response(t, txtRecord(meshInstance, "ID=!0000000a", "ShortName=A")))
	if len(nodes) != 1 || nodes[0].Port != 4404 || nodes[0].ID != "!0000000a" || nodes[0].ShortName != "A" {
		t.Fatalf("unexpected node after TXT: %+v", nodes)
	}
}

func TestCollectorIgnoresForeignPackets(t *testing.T) {
	const printer = "Printer._ipp._tcp.local."
	query := packMessage(t, dnsmessage.Message{
		Questions: []dnsmessage.Question{{Name: mustName(serviceName), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}},
		Answers:   []dnsmessage.Resource{ptrRecord(serviceName, meshInstance)},
	})
	other := response(t, ptrRecord("_ipp._tcp.local.", printer), srvRecord(printer, 631), txtRecord(printer, "id=!00000001"))
	wrongTarget := response(t, ptrRecord(serviceName, printer))
	full := nodeResponse(t, "!00000001", "ONE")
	for name, packet := range map[string][]byte{
		"query":         query,
		"other service": other,
		"wrong target":  wrongTarget,
		"garbage":       []byte("not a DNS message at all"),
		"empty":         nil,
		"header only":   full[:12],
	} {
		var c collector
		if nodes, ask := c.add(firstAddr, packet); len(nodes) != 0 || len(ask) != 0 {
			t.Errorf("%s: got %+v, ask %v", name, nodes, ask)
		}
	}
	// Cut off anywhere, a packet must not crash the search.
	for length := range full {
		var c collector
		c.add(firstAddr, full[:length])
	}
}

func TestCollectorCleansText(t *testing.T) {
	var c collector
	nodes, _ := c.add(firstAddr, response(t, ptrRecord(serviceName, meshInstance),
		txtRecord(meshInstance, "shortname= \x1b\n\u202eA\xffB"+strings.Repeat("x", 100), "id="+strings.Repeat("f", 100), "junk"),
	))
	if len(nodes) != 1 || nodes[0].ShortName != "ABxxxxxx" || nodes[0].ID != strings.Repeat("f", maxIDRunes) {
		t.Fatalf("got %+v", nodes)
	}
}

func TestCollectorLimitsNodes(t *testing.T) {
	var c collector
	records := make([]dnsmessage.Resource, 0, 4*maxSenderInstances)
	for i := range cap(records) {
		records = append(records, ptrRecord(serviceName, strings.Repeat("a", i+1)+"."+serviceName))
	}
	nodes, _ := c.add(firstAddr, response(t, records[0], records[1:]...))
	if len(nodes) != maxSenderInstances {
		t.Fatalf("one sender got %d nodes", len(nodes))
	}
	for i := range 2 * maxInstances {
		addr := netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)})
		c.add(addr, response(t, ptrRecord(serviceName, meshInstance)))
	}
	if len(c.instances) != maxInstances {
		t.Fatalf("kept %d nodes", len(c.instances))
	}
}

func TestMerge(t *testing.T) {
	linkLocal := netip.MustParseAddr("169.254.0.5")
	got := Merge([]Node{
		{ID: "!00000002", ShortName: "B", Address: secondAddr, Port: 4403},
		{ID: "!00000002", Address: linkLocal, Port: 4403},
		// One ID on two ports: the usable one must not be lost.
		{ID: "!00000001", Address: secondAddr, Port: 4402},
		{ID: "!00000001", ShortName: "A", Address: firstAddr, Port: 4403},
		{Address: firstAddr, Port: 4404, instance: "one"},
		{Address: firstAddr, Port: 4404, instance: "two"},
		{Address: firstAddr, Port: 4406},
	})
	want := []Node{
		{ID: "!00000001", ShortName: "A", Address: firstAddr, Port: 4403},
		{ID: "!00000002", ShortName: "B", Address: secondAddr, Port: 4403},
		{ID: "!00000001", Address: secondAddr, Port: 4402},
		{Address: firstAddr, Port: 4404, instance: "one"},
		{Address: firstAddr, Port: 4406},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("node %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// An unreadable reply is reported, but a sender can't flood the log.
func TestCollectorLogsUnreadableReplyOnce(t *testing.T) {
	var log bytes.Buffer
	old := logger
	logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() { logger = old })

	// The library rejects a dot within a label.
	const instance = "SecretX8._meshtastic._tcp.local."
	dotted := response(t, ptrRecord(serviceName, instance))
	dotted = bytes.Replace(dotted, []byte("SecretX8"), []byte("Secret.8"), 1)

	var c collector
	for range 3 {
		c.add(firstAddr, dotted)
		c.add(firstAddr, []byte("garbage"))
	}
	if got := strings.Count(log.String(), "\n"); got != 1 {
		t.Fatalf("want one line, got %q", log.String())
	}
	if strings.Contains(log.String(), "Secret") {
		t.Fatalf("the content is logged: %q", log.String())
	}
	c.add(secondAddr, dotted)
	if got := strings.Count(log.String(), "\n"); got != 2 {
		t.Fatalf("want a line for the other sender, got %q", log.String())
	}

	// Too many records are cut off, which isn't unreadable.
	log.Reset()
	var many collector
	records := make([]dnsmessage.Resource, maxRecords+1)
	for i := range records {
		records[i] = aRecord([4]byte{10, 0, 0, 1})
	}
	many.add(firstAddr, response(t, records[0], records[1:]...))
	many.add(secondAddr, nodeResponse(t, "!00000001", "ONE"))
	if log.Len() != 0 {
		t.Fatalf("unexpected log: %q", log.String())
	}
}

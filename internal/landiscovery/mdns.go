package landiscovery

import (
	"cmp"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/dns/dnsmessage"
)

const serviceName = "_meshtastic._tcp.local."

// Anyone on the network can send anything, so what is kept is limited.
const (
	maxRecords         = 64 // of one packet
	maxSenderInstances = 8  // one host may run several meshtasticd
	maxInstances       = 256
	maxShortNameRunes  = 8
	maxIDRunes         = 16
)

// Node is a node which announces itself in the local network.
type Node struct {
	// ID is like "!a1b2c3d4". It and ShortName are empty if not told.
	ID        string
	ShortName string
	Address   netip.Addr
	// Port is 0 if unknown.
	Port int

	// instance tells apart the services of one address.
	instance string
}

// SameService reports that two results of a scan are about one announcement, so
// the later one replaces the earlier.
func (n Node) SameService(other Node) bool {
	return n.Address == other.Address && n.instance == other.instance
}

// Merge returns every node once. A node found through several addresses is known
// by its ID; without one, the address and port tell nodes apart. An ID on two
// ports is listed twice, as only one of them may be usable.
func Merge(found []Node) []Node {
	sorted := slices.Clone(found)
	// The first address of a node is the one which is kept.
	slices.SortStableFunc(sorted, func(a, b Node) int {
		return cmp.Or(
			compareBool(a.Address.IsLinkLocalUnicast(), b.Address.IsLinkLocalUnicast()),
			a.Address.Compare(b.Address),
			cmp.Compare(a.Port, b.Port),
			cmp.Compare(a.instance, b.instance),
		)
	})

	type key struct {
		id      string
		address netip.Addr
		port    int
	}
	index := make(map[key]int, len(sorted))
	merged := make([]Node, 0, len(sorted))
	for _, node := range sorted {
		k := key{id: node.ID, port: node.Port}
		if node.ID == "" {
			k.address = node.Address
		}
		if i, ok := index[k]; ok {
			merged[i].ShortName = cmp.Or(merged[i].ShortName, node.ShortName)

			continue
		}
		index[k] = len(merged)
		merged = append(merged, node)
	}
	// Named nodes come first, in the order of names.
	slices.SortStableFunc(merged, func(a, b Node) int {
		return cmp.Or(
			compareBool(a.ShortName == "", b.ShortName == ""),
			cmp.Compare(strings.ToLower(a.ShortName), strings.ToLower(b.ShortName)),
			compareBool(a.ID == "", b.ID == ""),
			cmp.Compare(a.ID, b.ID),
		)
	})

	return merged
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

type instanceKey struct {
	address netip.Addr
	name    string
}

type instance struct {
	node   Node
	hasSRV bool
	hasTXT bool
	asked  bool
}

// collector puts together what the senders say. Records are grouped by the
// sender's address, which is the node's address too: every Wi-Fi node calls
// itself "Meshtastic", so names can't tell nodes apart.
type collector struct {
	instances map[instanceKey]*instance
	senders   map[netip.Addr]int
	// unreadable are the senders whose broken reply was logged.
	unreadable map[netip.Addr]bool
}

// add reads a packet. It returns the nodes the packet told something about, and
// the service instances whose missing records have to be asked for.
func (c *collector) add(sender netip.Addr, packet []byte) (nodes []Node, ask []dnsmessage.Name) {
	var parser dnsmessage.Parser
	header, err := parser.Start(packet)
	if err != nil {
		c.logUnreadable(sender, err)

		return nil, nil
	}
	// Queries, such as ours, say nothing about who is there.
	if !header.Response {
		return nil, nil
	}
	if err := parser.SkipAllQuestions(); err != nil {
		c.logUnreadable(sender, err)

		return nil, nil
	}

	var touched []*instance
	var names []dnsmessage.Name
	// touch returns nil for a name which isn't an instance of our service, or if
	// there are too many already.
	touch := func(name dnsmessage.Name) *instance {
		label, ok := strings.CutSuffix(strings.ToLower(name.String()), "."+serviceName)
		if !ok || label == "" {
			return nil
		}
		key := instanceKey{address: sender, name: label}
		known := c.instances[key]
		if known == nil {
			if len(c.instances) >= maxInstances || c.senders[sender] >= maxSenderInstances {
				return nil
			}
			if c.instances == nil {
				c.instances = make(map[instanceKey]*instance)
				c.senders = make(map[netip.Addr]int)
			}
			known = &instance{node: Node{Address: sender, instance: label}}
			c.instances[key] = known
			c.senders[sender]++
		}
		if !slices.Contains(touched, known) {
			touched = append(touched, known)
			names = append(names, name)
		}

		return known
	}

	left := maxRecords
	var broken error
	// fail notes why the rest of the packet can't be read.
	fail := func(err error) bool {
		broken = err

		return false
	}
	// read reads one section. A broken record ends the packet.
	read := func(next func() (dnsmessage.ResourceHeader, error), skip func() error) bool {
		for ; left > 0; left-- {
			h, err := next()
			if err != nil {
				return errors.Is(err, dnsmessage.ErrSectionDone) || fail(err)
			}
			switch h.Type {
			case dnsmessage.TypePTR:
				r, err := parser.PTRResource()
				if err != nil {
					return fail(err)
				}
				if strings.EqualFold(h.Name.String(), serviceName) {
					touch(r.PTR)
				}
			case dnsmessage.TypeSRV:
				r, err := parser.SRVResource()
				if err != nil {
					return fail(err)
				}
				if i := touch(h.Name); i != nil {
					i.node.Port, i.hasSRV = int(r.Port), true
				}
			case dnsmessage.TypeTXT:
				r, err := parser.TXTResource()
				if err != nil {
					return fail(err)
				}
				if i := touch(h.Name); i != nil {
					i.readTXT(r.TXT)
				}
			default:
				// The address records are not needed: the sender is the node.
				if err := skip(); err != nil {
					return fail(err)
				}
			}
		}

		return false
	}
	_ = read(parser.AnswerHeader, parser.SkipAnswer) &&
		read(parser.AuthorityHeader, parser.SkipAuthority) &&
		read(parser.AdditionalHeader, parser.SkipAdditional)
	if broken != nil {
		c.logUnreadable(sender, broken)
	}

	for n, i := range touched {
		nodes = append(nodes, i.node)
		if !i.asked && (!i.hasSRV || !i.hasTXT) {
			i.asked = true
			ask = append(ask, names[n])
		}
	}

	return nodes, ask
}

// logUnreadable logs once per sender, as anyone can send broken packets. The
// content is left out for the same reason.
func (c *collector) logUnreadable(sender netip.Addr, err error) {
	if c.unreadable[sender] || len(c.unreadable) >= maxInstances {
		return
	}
	if c.unreadable == nil {
		c.unreadable = make(map[netip.Addr]bool)
	}
	c.unreadable[sender] = true
	logger.Debug("unreadable reply", "sender", sender, "error", err)
}

func (i *instance) readTXT(txt []string) {
	i.hasTXT = true
	for _, entry := range txt {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "id":
			i.node.ID = cleanText(value, maxIDRunes)
		case "shortname":
			i.node.ShortName = cleanText(value, maxShortNameRunes)
		}
	}
}

// cleanText keeps what can be shown.
func cleanText(text string, maxRunes int) string {
	printable := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}

		return r
	}, text)))

	return string(printable[:min(len(printable), maxRunes)])
}

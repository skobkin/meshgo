package domain

import "strings"

// ReplacedPackets tells which packet a message has now, given one of a failed
// attempt to send it. Others may have received that attempt all the same, and
// answer it by its own packet ID. It is not safe for concurrent use.
type ReplacedPackets struct {
	current map[string]string
}

// Add notes that the packet next has taken the place of old.
func (p *ReplacedPackets) Add(old, next string) {
	if old == "" || next == "" || old == next {
		return
	}
	if p.current == nil {
		p.current = make(map[string]string)
	}
	// Earlier attempts lead to the latest one directly.
	for id, packet := range p.current {
		if packet == old {
			p.current[id] = next
		}
	}
	p.current[old] = next
	delete(p.current, next)
}

// Follow makes a reply or reaction refer to the packet which its original has now.
func (p *ReplacedPackets) Follow(msg *ChatMessage) {
	if next, ok := p.current[strings.TrimSpace(msg.ReplyToDeviceMessageID)]; ok {
		msg.ReplyToDeviceMessageID = next
	}
}

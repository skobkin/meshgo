package ui

import "github.com/skobkin/meshgo/internal/domain"

// chatMeta is the parsed metadata of a message and the JSON text it is from.
type chatMeta struct {
	text string
	meta messageMeta
	ok   bool
}

// chatMetaCache spares parsing again, on every change of the store, the metadata
// of the open chat. An entry is reused for the same JSON text only, which alone
// decides the result, so it cannot be out of date. Nil is a cache which keeps
// nothing.
type chatMetaCache struct {
	last []*chatMeta
}

// read returns the metadata of each message, and keeps no other.
func (c *chatMetaCache) read(messages []domain.ChatMessage) []*chatMeta {
	var last []*chatMeta
	if c != nil {
		last = c.last
	}
	out := make([]*chatMeta, len(messages))
	// Most messages are where they were, so they are found without hashing
	// their texts.
	var byText map[string]*chatMeta
	for i, msg := range messages {
		if i < len(last) && last[i].text == msg.MetaJSON {
			out[i] = last[i]

			continue
		}
		if byText == nil {
			byText = make(map[string]*chatMeta, len(last))
			for _, parsed := range last {
				byText[parsed.text] = parsed
			}
		}
		parsed := byText[msg.MetaJSON]
		if parsed == nil {
			parsed = &chatMeta{text: msg.MetaJSON}
			parsed.meta, parsed.ok = parseMessageMeta(msg.MetaJSON)
			byText[msg.MetaJSON] = parsed
		}
		out[i] = parsed
	}
	if c != nil {
		c.last = out
	}

	return out
}

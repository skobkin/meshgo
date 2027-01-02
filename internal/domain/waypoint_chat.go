package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// waypointMetaKey marks the chat line of a waypoint in ChatMessage.MetaJSON.
const waypointMetaKey = "waypoint_id"

// DefaultWaypointSymbol stands for a waypoint without a usable icon.
const DefaultWaypointSymbol = "📍"

// WaypointIDFromMeta tells which waypoint a chat line is about.
func WaypointIDFromMeta(metaJSON string) (uint32, bool) {
	// Most lines are texts, which need no parsing.
	if !strings.Contains(metaJSON, waypointMetaKey) {
		return 0, false
	}
	var meta struct {
		ID uint32 `json:"waypoint_id"`
	}
	if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil || meta.ID == 0 {
		return 0, false
	}

	return meta.ID, true
}

// WithWaypointID adds the waypoint to the metadata of a chat line.
func WithWaypointID(metaJSON string, id uint32) string {
	meta := map[string]any{}
	if metaJSON != "" {
		decoder := json.NewDecoder(bytes.NewReader([]byte(metaJSON)))
		// Numbers stay as they are written.
		decoder.UseNumber()
		if err := decoder.Decode(&meta); err != nil {
			meta = map[string]any{}
		}
	}
	meta[waypointMetaKey] = id
	raw, err := json.Marshal(meta)
	if err != nil {
		return metaJSON
	}

	return string(raw)
}

// WaypointSymbol is the character to show for the icon of a waypoint.
func WaypointSymbol(icon uint32) string {
	r := rune(icon) // #nosec G115 -- checked below.
	if icon > utf8.MaxRune || !utf8.ValidRune(r) || !unicode.IsGraphic(r) || unicode.IsSpace(r) {
		return DefaultWaypointSymbol
	}

	return string(r)
}

// WaypointChatBody is the text of the chat line of a waypoint.
func WaypointChatBody(waypoint Waypoint) string {
	name := strings.TrimSpace(waypoint.Name)
	if !HasVisibleText(name) {
		name = "Waypoint"
	}
	body := WaypointSymbol(waypoint.Icon) + " " + name
	if description := strings.TrimSpace(waypoint.Description); description != "" {
		body += "\n" + description
	}

	return body
}

// HasVisibleText tells whether a text shows anything: one of invisible
// characters alone, which a stranger can send, does not.
func HasVisibleText(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		// A mark shows on a letter only, fillers count as letters and the empty
		// Braille pattern as a symbol.
		return unicode.IsGraphic(r) && !unicode.IsSpace(r) && r != '\u2800' &&
			!unicode.In(r, unicode.M, unicode.Other_Default_Ignorable_Code_Point)
	})
}

// OwnWaypointLine returns the latest own chat line of a waypoint, with the chat
// key which its history has now.
func (s *ChatStore) OwnWaypointLine(id uint32) (ChatMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out ChatMessage
	found := false
	for key, messages := range s.messages {
		for _, message := range messages {
			if message.Direction != MessageDirectionOut || (found && message.At.Before(out.At)) {
				continue
			}
			if waypoint, ok := WaypointIDFromMeta(message.MetaJSON); ok && waypoint == id {
				out, found = message, true
				out.ChatKey, out.ChatRevision = key, s.revisionLocked()
			}
		}
	}

	return out, found
}

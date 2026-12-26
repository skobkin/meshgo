package ui

import (
	"slices"
	"testing"
)

func TestChatMenuFor(t *testing.T) {
	var got []string
	record := func(what string) func(string, uint64) {
		return func(key string, revision uint64) {
			if key != "k" || revision != 9 {
				t.Errorf("%s got %q %d", what, key, revision)
			}
			got = append(got, what)
		}
	}
	all := chatMenuEvents{
		Share: record("share"), NodeInfo: record("info"), Close: record("close"), Delete: record("delete"),
	}
	for _, c := range []struct {
		name     string
		state    chatMenuState
		closable bool
		events   chatMenuEvents
		want     []string
	}{
		{"channel", chatMenuState{Share: true}, true, all, []string{"Share channel", "Close chat"}},
		{"other channel", chatMenuState{Share: true}, false, all, []string{"Share channel"}},
		{"loading", chatMenuState{Share: true, ShareDisabled: true}, false, all, []string{"(Share channel)"}},
		{"dm", chatMenuState{NodeInfo: true, Delete: true}, true, all, []string{"Node info", "Close chat", "Delete history"}},
		{"removed", chatMenuState{Delete: true}, true, all, []string{"Close chat", "Delete history"}},
		{"no events", chatMenuState{Share: true, Delete: true}, true, chatMenuEvents{}, nil},
	} {
		menu := chatMenuFor(c.state, "k", 9, c.closable, c.events)
		var labels []string
		got = nil
		for _, item := range menu.Items {
			if item.Disabled {
				labels = append(labels, "("+item.Label+")")

				continue
			}
			labels = append(labels, item.Label)
			item.Action()
		}
		if !slices.Equal(labels, c.want) {
			t.Errorf("%s: %v, want %v", c.name, labels, c.want)
		}
		if len(got) != len(menu.Items) && c.name != "loading" {
			t.Errorf("%s: events %v", c.name, got)
		}
	}
}

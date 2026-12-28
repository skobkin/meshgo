package ui

import (
	"bytes"
	"sync/atomic"
	"testing"

	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestNodeSecuritySettingsPageSaysThatTheShownKeyIsOutdated(t *testing.T) {
	oldKey, newKey := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{security: app.NodeSecuritySettings{PublicKey: oldKey}})
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!00000001", PublicKey: oldKey})
	f.dep.Data.NodeStore = store
	page := f.show(newNodeSecuritySettingsPage, "Reloaded security settings from device.")
	if showsText(page, outdatedPublicKeyNote) {
		t.Fatal("the key is current")
	}

	// As after a profile import.
	store.Upsert(domain.Node{NodeID: "!00000001", PublicKey: newKey})
	publishNodeStoreChanged(f.bus, 1)
	f.ui.waitFor(t, func() bool { return showsText(page, outdatedPublicKeyNote) })

	f.spy.security.PublicKey = newKey
	fynetest.Tap(mustFindButtonByText(t, page, "Reload"))
	f.ui.waitFor(t, func() bool { return !showsText(page, outdatedPublicKeyNote) })
}

func TestNodeSecuritySettingsPageSaysOnlyThatTheValuesAreFromAnotherNode(t *testing.T) {
	oldKey, newKey := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{security: app.NodeSecuritySettings{PublicKey: oldKey}})
	var identity atomic.Uint64
	f.dep.Data.CurrentNodeIdentity = identity.Load
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!00000001", PublicKey: oldKey})
	f.dep.Data.NodeStore = store
	page := f.show(newNodeSecuritySettingsPage, "Reloaded security settings from device.")
	store.Upsert(domain.Node{NodeID: "!00000001", PublicKey: newKey})
	publishNodeStoreChanged(f.bus, 1)
	f.ui.waitFor(t, func() bool { return showsText(page, outdatedPublicKeyNote) })

	identity.Store(1)
	f.bus.Publish(bus.TopicLocalNode, busmsg.LocalNodeInfo{})
	f.ui.waitFor(t, func() bool {
		return showsText(page, loadedElsewhereStatus) && !showsText(page, outdatedPublicKeyNote)
	})
}

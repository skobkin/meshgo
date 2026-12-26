package ui

import (
	"github.com/skobkin/meshgo/internal/bus"
)

const loadedElsewhereStatus = "These settings were loaded from another node. Press Reload before saving."

// nodeSettingsLoads keeps a page from saving anything but what it has loaded from
// the node which is connected now: a form which wasn't filled holds empty values,
// and those of another node don't belong to this one. It lives on the UI thread.
type nodeSettingsLoads struct {
	dep     RuntimeDependencies
	running int
	loaded  bool
	// node is the identity of the node which was loaded from.
	node uint64
	// wanted tells that the page itself would let the user save.
	wanted bool
}

func (l *nodeSettingsLoads) identity() uint64 {
	if l.dep.Data.CurrentNodeIdentity == nil {
		return 0
	}

	return l.dep.Data.CurrentNodeIdentity()
}

func (l *nodeSettingsLoads) fromAnotherNode() bool {
	return l.loaded && l.node != l.identity()
}

// obstacle tells why the page can't be saved, or "".
func (l *nodeSettingsLoads) obstacle() string {
	switch {
	case !isNodeSettingsConnected(l.dep):
		return "Save is unavailable while disconnected."
	case !nodeSettingsCanLoad(l.dep):
		return "Save is unavailable until the node's download is done."
	case l.running > 0 || !l.loaded:
		return "Save is unavailable until the settings have been loaded from the node."
	case l.fromAnotherNode():
		return loadedElsewhereStatus
	default:
		return ""
	}
}

// trackLoad is for every load of the page's settings. The returned func takes
// its result.
func (c *nodeSettingsPageControls) trackLoad() func(error) {
	node := c.loads.identity()
	c.loads.running++
	c.applySave()

	return func(err error) {
		c.loads.running--
		if err == nil {
			c.loads.loaded, c.loads.node = true, node
		}
		c.applySave()
	}
}

// allowSave is what the page calls instead of enabling its Save button.
func (c *nodeSettingsPageControls) allowSave(wanted bool) {
	c.loads.wanted = wanted
	c.applySave()
}

func (c *nodeSettingsPageControls) applySave() {
	if c.loads.wanted && c.loads.obstacle() == "" {
		c.saveButton.Enable()
	} else {
		c.saveButton.Disable()
	}
}

// guardSave puts the same condition in front of the page's save itself.
func (c *nodeSettingsPageControls) guardSave() {
	save := c.saveButton.OnTapped
	if save == nil {
		return
	}
	c.saveButton.OnTapped = func() {
		if obstacle := c.loads.obstacle(); obstacle != "" {
			c.SetStatus(obstacle, 0, 1)

			return
		}
		save()
	}
}

// watchLoads follows what the obstacles depend on. The page lives as long as the
// app, so the listeners are never stopped.
func (c *nodeSettingsPageControls) watchLoads() {
	onChange := func() {
		c.applySave()
		if c.loads.fromAnotherNode() {
			c.SetStatus(loadedElsewhereStatus, 0, 1)
		}
	}
	for _, topic := range []string{bus.TopicDownloadStatus, bus.TopicNodeCapabilities} {
		listenChangesOn(c.loads.dep.Data.Bus, topic, scheduleOnUI, onChange)
	}
}

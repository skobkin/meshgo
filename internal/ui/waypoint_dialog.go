package ui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	waypointDialogWidth  float32 = 460
	waypointDialogHeight float32 = 640
	waypointPrivacyText          = "Everyone on the channel can see this waypoint, and with it the place."
)

// waypointIcons are offered for a waypoint. Each is one character, which is all
// that the packet holds.
var waypointIcons = []string{
	"📍", "🏠", "⛺", "🚗", "🅿", "🚲", "⛰", "🌲", "💧", "🔥",
	"⚠", "🚩", "⭐", "🍴", "⛽", "🏥", "📡", "⚓", "👋", "🎉",
}

// waypointExpiryChoice is one entry of the expiry select. Without a duration it
// keeps the time at, which is zero for never.
type waypointExpiryChoice struct {
	label string
	after time.Duration
	at    time.Time
}

// waypointDialog edits a new or an existing waypoint.
type waypointDialog struct {
	ui *waypointUI
	// id is 0 for a new one. baseline is the waypoint as the fields show it, and
	// seen the version which the user was told about.
	id             uint32
	baseline, seen domain.Waypoint
	// latitudeAt and longitudeAt are what the fields were filled with.
	latitudeAt, longitudeAt float64
	localID                 string
	now                     func() time.Time

	name, latitude, longitude *widget.Entry
	description               *widget.Entry
	nameCount, descCount      *themedText
	icon                      uint32
	iconButton                *widget.Button
	channel                   *widget.Select
	channelKeys               []string
	revision                  uint64
	expiry                    *widget.Select
	expiries                  []waypointExpiryChoice
	locked                    *widget.Check
	status, warning           *widget.Label
	reload                    *widget.Button
	save, cancel              *widget.Button
	mark                      *experimentalMark
	// fields and layout are refreshed when their parts appear or go.
	fields, layout *fyne.Container
	dialog         *dialog.CustomDialog
	state          waypointSendState
	stopWatching   func()
	gone, refused  bool
}

// showWaypointDialog opens the dialog for the waypoint with the ID, or for a new
// one at the place.
func showWaypointDialog(u *waypointUI, id uint32, latitude, longitude float64) *waypointDialog {
	d := &waypointDialog{ui: u, id: id, localID: u.localID(), now: time.Now}
	if id != 0 {
		stored, ok := u.source.Get(id)
		if !ok {
			return nil
		}
		d.baseline, d.seen = stored, stored
	}
	d.build()
	if id == 0 {
		d.fill(domain.Waypoint{Latitude: latitude, Longitude: longitude, Icon: 0x1F4CD})
	} else {
		d.fill(d.baseline)
	}
	d.stopWatching = u.watch(d.follow)
	d.dialog.SetOnClosed(func() {
		d.state.close()
		d.stopWatching()
		d.mark.tooltips.Hide(nil)
	})
	d.update()
	d.dialog.Show()

	return d
}

func (d *waypointDialog) build() {
	changed := func(string) {
		d.state.failure = ""
		d.update()
	}
	entry := func() *widget.Entry {
		e := widget.NewEntry()
		e.OnChanged = changed

		return e
	}
	d.name, d.latitude, d.longitude = entry(), entry(), entry()
	d.description = entry()
	d.description.MultiLine = true
	d.description.Wrapping = fyne.TextWrapWord
	d.description.SetMinRowsVisible(3)
	count := func() *themedText {
		t := newThemedText("", widgets.WindowColorMuted)
		t.SizeOffset, t.Alignment = -2, fyne.TextAlignTrailing

		return t
	}
	d.nameCount, d.descCount = count(), count()

	d.iconButton = widget.NewButton("Change icon", d.pickIcon)
	d.channel = widget.NewSelect(nil, changed)
	d.expiry = widget.NewSelect(nil, changed)
	d.locked = widget.NewCheck("Only I can change it", func(bool) { changed("") })

	d.status = widget.NewLabel("")
	d.status.Wrapping = fyne.TextWrapWord
	d.warning = widget.NewLabel("")
	d.warning.Wrapping = fyne.TextWrapWord
	d.warning.Importance = widget.WarningImportance
	d.reload = widget.NewButton("Load the new version", func() {
		current, ok := d.ui.source.Get(d.id)
		if !ok {
			return
		}
		d.baseline, d.seen = current, current
		// Or the channel of the old version would stay selected.
		d.channelKeys = nil
		d.fill(current)
		d.follow()
	})
	d.save = widget.NewButton("Send", d.send)
	d.save.Importance = widget.HighImportance

	// A tooltip of the window would lie under the dialog.
	tooltipLayer := container.NewWithoutLayout()
	dep := d.ui.dep
	dep.tooltips = widgets.NewHoverTooltipManager(tooltipLayer)
	d.mark = newExperimentalMark(dep, experimentalWaypoints)

	privacy := widget.NewLabel(waypointPrivacyText)
	privacy.Wrapping = fyne.TextWrapWord
	// They show only once there is something to tell.
	d.warning.Hide()
	d.reload.Hide()

	field := func(value, below fyne.CanvasObject) fyne.CanvasObject {
		return container.New(layout.NewCustomPaddedVBoxLayout(0), value, below)
	}
	form := container.New(layout.NewFormLayout(),
		widget.NewLabel("Name"), field(d.name, d.nameCount),
		widget.NewLabel("Description"), field(d.description, d.descCount),
		widget.NewLabel("Icon"), container.NewHBox(d.iconButton),
		widget.NewLabel("Latitude"), d.latitude,
		widget.NewLabel("Longitude"), d.longitude,
		widget.NewLabel("Channel"), d.channel,
		widget.NewLabel("Expires"), d.expiry,
		widget.NewLabel("Lock"), d.locked,
	)
	d.fields = container.NewVBox(
		container.NewBorder(nil, nil, nil, d.mark, privacy),
		d.warning,
		container.NewHBox(d.reload),
		form,
	)
	// The scroll bar lies over the right edge.
	body := container.NewVScroll(container.NewBorder(nil, nil, nil, horizontalSpacer(theme.Padding()*2), d.fields))
	title := "New waypoint"
	if d.id != 0 {
		title = "Edit waypoint"
	}
	// The status stays in view, under the fields which may scroll.
	d.layout = container.NewBorder(nil, d.status, nil, nil, body)
	content := container.NewStack(d.layout, tooltipLayer)
	d.dialog = dialog.NewCustomWithoutButtons(title, content, d.ui.window)
	d.cancel = widget.NewButton("Cancel", d.dialog.Hide)
	d.dialog.SetButtons([]fyne.CanvasObject{d.cancel, d.save})
	size := d.ui.window.Canvas().Size()
	d.dialog.Resize(fyne.NewSize(
		min(waypointDialogWidth, size.Width), min(waypointDialogHeight, size.Height),
	))
}

// fill puts the waypoint into the fields.
func (d *waypointDialog) fill(w domain.Waypoint) {
	d.name.SetText(waypointNameText(w.Name))
	d.description.SetText(w.Description)
	d.latitudeAt, d.longitudeAt = w.Latitude, w.Longitude
	d.latitude.SetText(waypointCoordinateText(w.Latitude))
	d.longitude.SetText(waypointCoordinateText(w.Longitude))
	d.setIcon(w.Icon)
	d.locked.SetChecked(w.LockedTo != "")
	d.fillChannels(w.ChatKey)

	d.expiries = []waypointExpiryChoice{
		{label: "In 1 hour", after: time.Hour},
		{label: "In 8 hours", after: 8 * time.Hour},
		{label: "In 1 day", after: 24 * time.Hour},
		{label: "In 1 week", after: 7 * 24 * time.Hour},
		{label: "Never"},
	}
	selected := 2
	if d.id != 0 {
		selected = len(d.expiries) - 1
		if !w.Expire.IsZero() {
			d.expiries = append([]waypointExpiryChoice{{label: "Unchanged (" + waypointTime(w.Expire) + ")", at: w.Expire}},
				d.expiries...)
			selected = 0
		}
	}
	labels := make([]string, len(d.expiries))
	for i, choice := range d.expiries {
		labels[i] = choice.label
	}
	d.expiry.SetOptions(labels)
	d.expiry.SetSelectedIndex(selected)
}

// waypointNameText is a name for the entry, which holds one line.
func waypointNameText(name string) string { return strings.Map(waypointCleanRune, name) }

// waypointCoordinateText has the 7 decimals of the packet, without the zeros at
// the end.
func waypointCoordinateText(degrees float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(degrees, 'f', 7, 64), "0"), ".")
}

// fillChannels lists the channels, and keeps the selected one. wanted is the
// chat key to select, the primary channel if empty. A choice which got lost is
// left to the user, as another channel has other readers.
func (d *waypointDialog) fillChannels(wanted string) {
	lost := wanted == "" && d.channelKeys != nil && d.channel.SelectedIndex() < 0
	if wanted == "" {
		wanted = domain.ChatKeyForChannel(0)
	}
	if at := d.channel.SelectedIndex(); at >= 0 && at < len(d.channelKeys) {
		wanted = d.channelKeys[at]
		if d.ui.channels != nil {
			wanted, _ = d.ui.channels.CurrentChatKey(wanted, d.revision)
		}
	}
	var chats []domain.Chat
	var revision uint64
	// A move made while reading would leave keys of another revision.
	for d.ui.channels != nil {
		revision = d.ui.channels.Revision()
		chats = d.ui.channels.ChatListSorted()
		if d.ui.channels.Revision() == revision {
			break
		}
	}
	chats = slices.DeleteFunc(chats, func(c domain.Chat) bool {
		return domain.IsDMChat(c) || domain.IsRetiredKey(c.Key)
	})
	slices.SortFunc(chats, func(a, b domain.Chat) int { return strings.Compare(a.Key, b.Key) })

	keys := make([]string, 0, len(chats)+1)
	labels := make([]string, 0, len(chats)+1)
	add := func(key, label string) {
		// Selected by text, so two channels of one name have to differ.
		if slices.Contains(labels, label) {
			label = fmt.Sprintf("%s (%d)", label, len(labels)+1)
		}
		keys, labels = append(keys, key), append(labels, label)
	}
	for _, chat := range chats {
		add(chat.Key, domain.ChatDisplayTitle(chat))
	}
	if !slices.Contains(keys, wanted) {
		switch {
		case domain.IsRetiredKey(wanted):
			add(wanted, "Removed channel")
		case wanted != domain.ChatKeyForChannel(0):
			add(wanted, domain.ChatTitleByKey(d.ui.channels, wanted))
		case len(keys) == 0:
			add(wanted, "Primary channel")
		}
	}
	d.channelKeys, d.revision = keys, revision
	// Not a change of the user, which would drop the reason of the last send.
	changed := d.channel.OnChanged
	d.channel.OnChanged = nil
	d.channel.SetOptions(labels)
	if lost {
		d.channel.ClearSelected()
	} else {
		d.channel.SetSelectedIndex(max(0, slices.Index(keys, wanted)))
	}
	d.channel.OnChanged = changed
}

func (d *waypointDialog) setIcon(icon uint32) {
	d.icon = icon
	d.iconButton.SetIcon(waypointPicture(icon))
}

func (d *waypointDialog) pickIcon() {
	c := d.ui.window.Canvas()
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(d.iconButton)
	openChatEmojiPicker(c, chatAnchor{Position: at, Size: d.iconButton.Size()}, false, waypointIcons, "Use ",
		func(emoji string) {
			d.setIcon(uint32([]rune(emoji)[0])) // #nosec G115 -- a code point of the list.
			d.state.failure = ""
			d.update()
		}, nil)
}

// draft reads the fields. The error tells what the user has to correct.
func (d *waypointDialog) draft() (domain.WaypointDraft, string) {
	number := func(text string) (float64, bool) {
		value, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(text), ",", ".", 1), 64)

		return value, err == nil
	}
	latitude, okLatitude := number(d.latitude.Text)
	longitude, okLongitude := number(d.longitude.Text)
	// An untouched field keeps the place exactly, so that an edit doesn't move it.
	if d.latitude.Text == waypointCoordinateText(d.latitudeAt) {
		latitude = d.latitudeAt
	}
	if d.longitude.Text == waypointCoordinateText(d.longitudeAt) {
		longitude = d.longitudeAt
	}
	switch {
	case len(d.name.Text) > domain.MaxWaypointNameBytes:
		return domain.WaypointDraft{}, "The name is too long."
	case len(d.description.Text) > domain.MaxWaypointDescriptionBytes:
		return domain.WaypointDraft{}, "The description is too long."
	case !okLatitude || !okLongitude || !domain.ValidWaypointCoordinates(latitude, longitude):
		return domain.WaypointDraft{}, "Enter a latitude from -90 to 90 and a longitude from -180 to 180."
	}
	draft := domain.WaypointDraft{
		ID: d.id, LocalNodeID: d.localID, Latitude: latitude, Longitude: longitude,
		Name: strings.TrimSpace(d.name.Text), Description: strings.TrimSpace(d.description.Text),
		Icon: d.icon, Locked: d.locked.Checked,
	}
	// The open list of the select keeps the names which it was opened with. Without
	// a key the waypoint would go to the primary channel.
	at := d.channel.SelectedIndex()
	if at < 0 || at >= len(d.channelKeys) {
		return domain.WaypointDraft{}, "The channels have changed. Choose the channel again."
	}
	draft.ChatKey, draft.ChatRevision = d.channelKeys[at], d.revision
	if at := d.expiry.SelectedIndex(); at >= 0 && at < len(d.expiries) {
		choice := d.expiries[at]
		draft.Expire = choice.at
		if choice.after > 0 {
			draft.Expire = d.now().Add(choice.after)
		}
	}

	return draft, ""
}

// update sets what depends on the fields and on the send.
func (d *waypointDialog) update() {
	// Built in steps, each of which reports a change.
	if d.save == nil || d.expiry.SelectedIndex() < 0 {
		return
	}
	count := func(t *themedText, text string, limit int) {
		t.SetText(fmt.Sprintf("%d/%d bytes", len(text), limit))
		name := widgets.WindowColorMuted
		if len(text) > limit {
			name = widgets.WindowColorBad
		}
		t.SetColorName(name)
	}
	count(d.nameCount, d.name.Text, domain.MaxWaypointNameBytes)
	count(d.descCount, d.description.Text, domain.MaxWaypointDescriptionBytes)

	_, problem := d.draft()
	blocked := d.ui.sendBlocked()
	if blocked != "" {
		problem = blocked + "."
		d.state.forgetRefusal()
	}
	text := d.state.text()
	// Why nothing can be sent now goes before what happened earlier.
	if text == "" || (blocked != "" && !d.state.busy) {
		text = problem
	}
	d.status.SetText(text)
	setObjectShown(d.status, text != "")
	d.fields.Refresh()
	d.layout.Refresh()

	setDisabled(d.save, problem != "" || d.state.blocked() || d.gone || d.refused)
	setDisabled(d.cancel, d.state.busy)
	for _, w := range []fyne.Disableable{
		d.name, d.description, d.latitude, d.longitude, d.iconButton, d.channel, d.expiry, d.locked,
	} {
		setDisabled(w, d.state.busy)
	}
	setDisabled(d.reload, d.state.busy)
}

func setDisabled(w fyne.Disableable, disabled bool) {
	switch {
	case disabled:
		w.Disable()
	case w.Disabled():
		w.Enable()
	}
}

// follow tells about what others have done to the waypoint meanwhile, and takes
// the channels which are known now. During a send, which ends in another call,
// everything stays as it is.
func (d *waypointDialog) follow() {
	if d.state.busy {
		d.update()

		return
	}
	d.fillChannels("")
	warning, reload := "", false
	d.gone, d.refused = false, false
	save := "Send"
	if d.id != 0 {
		current, ok := d.ui.source.Get(d.id)
		switch {
		case !ok:
			d.gone = true
			warning = "This waypoint was deleted or has expired meanwhile."
		case !current.EditableBy(d.localID):
			d.refused = true
			warning = "Only " + d.ui.name(current.LockedTo) + " can change this waypoint now."
		case !sameWaypointContent(current, d.baseline):
			reload, save = true, "Send anyway"
			warning = d.ui.name(current.From) + " has changed this waypoint meanwhile. Sending replaces that version."
		}
		// What is shown now is what "Send" replaces.
		if ok && !d.refused {
			d.seen = current
		}
	}
	d.warning.SetText(warning)
	setObjectShown(d.warning, warning != "")
	setObjectShown(d.reload, reload)
	d.save.SetText(save)
	d.update()
}

// sameWaypointContent ignores when a version was heard, and its channel.
func sameWaypointContent(a, b domain.Waypoint) bool {
	return a.Latitude == b.Latitude && a.Longitude == b.Longitude && a.Name == b.Name &&
		a.Description == b.Description && a.Icon == b.Icon && a.Expire.Equal(b.Expire) && a.LockedTo == b.LockedTo
}

func (d *waypointDialog) send() {
	// A change may not have been reported yet.
	if d.id != 0 {
		current, ok := d.ui.source.Get(d.id)
		if !ok || !sameWaypointContent(current, d.seen) {
			d.follow()
			// The warning tells why. A waypoint which is back at what the fields
			// were filled with has nothing to warn about.
			if d.gone || d.refused || !sameWaypointContent(current, d.baseline) {
				return
			}
		}
	}
	draft, problem := d.draft()
	if problem != "" {
		d.update()

		return
	}
	d.state.start(d.ui, func(ctx context.Context) error {
		_, err := d.ui.source.Save(ctx, draft)

		return err
	}, d.follow, d.dialog.Hide)
}

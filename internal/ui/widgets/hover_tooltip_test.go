package widgets

import (
	"net/url"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func TestTooltipPopupPosition(t *testing.T) {
	gap := theme.Padding()
	tests := []struct {
		name      string
		anchorPos fyne.Position
		anchor    fyne.Size
		popup     fyne.Size
		canvas    fyne.Size
		want      fyne.Position
	}{
		{
			name:      "fits below",
			anchorPos: fyne.NewPos(10, 20),
			anchor:    fyne.NewSize(30, 10),
			popup:     fyne.NewSize(40, 20),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(10, 20+10+gap),
		},
		{
			name:      "falls back above when below overflows",
			anchorPos: fyne.NewPos(30, 90),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(50, 30),
			canvas:    fyne.NewSize(200, 120),
			want:      fyne.NewPos(30, 90-30-gap),
		},
		{
			name:      "clamps right edge",
			anchorPos: fyne.NewPos(170, 20),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(60, 20),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(200-60-gap, 20+10+gap),
		},
		{
			name:      "clamps top when popup too tall",
			anchorPos: fyne.NewPos(30, 10),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(100, 300),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(30, 0),
		},
		{
			name:      "clamps left edge with padding",
			anchorPos: fyne.NewPos(0, 20),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(60, 20),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(gap, 20+10+gap),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tooltipPopupPosition(tc.anchorPos, tc.anchor, tc.popup, tc.canvas)
			if got != tc.want {
				t.Fatalf("unexpected position: got %v want %v", got, tc.want)
			}
		})
	}
}

func TestTooltipWidgetBuildTooltip_Label(t *testing.T) {
	w := NewTooltipLabel("✓", "Sent", nil)

	got := w.buildTooltip()
	label, ok := got.(*widget.Label)
	if !ok {
		t.Fatalf("expected label tooltip, got %T", got)
	}
	if label.Text != "Sent" {
		t.Fatalf("unexpected tooltip text: %q", label.Text)
	}

	w.SetBadge("", "Sent")
	if got := w.buildTooltip(); got != nil {
		t.Fatalf("expected nil tooltip for empty badge text, got %T", got)
	}
}

func TestTooltipWidgetBuildTooltip_LabelPrebuiltContent(t *testing.T) {
	w := NewTooltipLabel("✓", "Sent", nil)
	prebuilt := widget.NewLabel("Sent by radio")
	w.SetBadgeWithContent("✓", prebuilt)

	if got := w.buildTooltip(); got != prebuilt {
		t.Fatalf("expected prebuilt tooltip object to be reused")
	}
}

func TestTooltipWidgetBuildTooltip_RichText(t *testing.T) {
	w := NewTooltipRichText(
		[]widget.RichTextSegment{
			&widget.TextSegment{Text: "▆", Style: widget.RichTextStyleInline},
		},
		[]widget.RichTextSegment{
			&widget.TextSegment{Text: "RSSI: ", Style: widget.RichTextStyleInline},
			&widget.TextSegment{Text: "-98", Style: widget.RichTextStyleInline},
		},
		nil,
	)

	got := w.buildTooltip()
	rich, ok := got.(*widget.RichText)
	if !ok {
		t.Fatalf("expected richtext tooltip, got %T", got)
	}
	if len(rich.Segments) != 2 {
		t.Fatalf("unexpected tooltip segment count: %d", len(rich.Segments))
	}

	w.rich.Segments = []widget.RichTextSegment{
		&widget.TextSegment{Text: " ", Style: widget.RichTextStyleInline},
	}
	if got := w.buildTooltip(); got != nil {
		t.Fatalf("expected nil tooltip for empty rich badge content, got %T", got)
	}
}

func TestHoverTooltipManagerHideOwnerSemantics(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner := NewTooltipLabel("✓", "Sent", manager)
	other := NewTooltipLabel("☁", "via MQTT", manager)
	root := container.New(layout.NewStackLayout(), container.NewHBox(owner, other), layer)

	win := app.NewWindow("tooltip")
	win.SetContent(root)
	win.Resize(fyne.NewSize(320, 200))
	win.Show()

	manager.Show(owner, widget.NewLabel("tip"))
	if len(layer.Objects) != 1 {
		t.Fatalf("expected tooltip to be visible, got %d objects", len(layer.Objects))
	}

	manager.Hide(other)
	if len(layer.Objects) != 1 {
		t.Fatalf("tooltip should remain visible on mismatched owner hide, got %d objects", len(layer.Objects))
	}

	manager.Hide(owner)
	if len(layer.Objects) != 0 {
		t.Fatalf("expected tooltip to be hidden, got %d objects", len(layer.Objects))
	}
}

func TestHideTooltipWidgets_RecursivelyHidesOwnedTooltip(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner := NewTooltipLabel("✓", "Sent", manager)
	root := container.New(layout.NewStackLayout(), container.NewVBox(owner), layer)

	win := app.NewWindow("tooltip")
	win.SetContent(root)
	win.Resize(fyne.NewSize(320, 200))
	win.Show()

	manager.Show(owner, widget.NewLabel("tip"))
	if len(layer.Objects) != 1 {
		t.Fatalf("expected tooltip to be visible, got %d objects", len(layer.Objects))
	}

	HideTooltipWidgets([]fyne.CanvasObject{container.NewHBox(owner)})
	if len(layer.Objects) != 0 {
		t.Fatalf("expected tooltip to be hidden by recursive cleanup, got %d objects", len(layer.Objects))
	}
}

func TestHoverTooltipManagerShow_KeepsTooltipInsideLayerNearTopRight(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner := NewTooltipLabel("✓", "Sent", manager)

	content := container.NewWithoutLayout(owner)
	root := container.New(layout.NewStackLayout(), content, layer)

	win := app.NewWindow("tooltip")
	win.SetContent(root)
	win.Resize(fyne.NewSize(320, 140))
	win.Show()

	owner.Resize(owner.MinSize())
	owner.Move(fyne.NewPos(302, 2))
	content.Refresh()
	root.Refresh()

	manager.Show(owner, widget.NewLabel("Failed: NO_ROUTE"))
	if len(layer.Objects) != 1 {
		t.Fatalf("expected tooltip to be visible, got %d objects", len(layer.Objects))
	}

	bubble := layer.Objects[0]
	layerSize := layer.Size()
	bubblePos := bubble.Position()
	bubbleSize := bubble.Size()
	epsilon := float32(0.5)

	if bubblePos.X < -epsilon || bubblePos.Y < -epsilon {
		t.Fatalf("tooltip placed outside top/left bounds: pos=%v", bubblePos)
	}
	if bubblePos.X+bubbleSize.Width > layerSize.Width+epsilon {
		t.Fatalf("tooltip placed outside right bound: pos=%v size=%v layer=%v", bubblePos, bubbleSize, layerSize)
	}
	if bubblePos.Y+bubbleSize.Height > layerSize.Height+epsilon {
		t.Fatalf("tooltip placed outside bottom bound: pos=%v size=%v layer=%v", bubblePos, bubbleSize, layerSize)
	}
}

func TestCloneRichTextSegments_DeepCopy(t *testing.T) {
	linkURL, err := url.Parse("https://example.org")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	top := &widget.TextSegment{Text: "top", Style: widget.RichTextStyleInline}
	paraInner := &widget.TextSegment{Text: "inner", Style: widget.RichTextStyleInline}
	para := &widget.ParagraphSegment{Texts: []widget.RichTextSegment{paraInner}}
	link := &widget.HyperlinkSegment{Text: "link", URL: linkURL}
	listInner := &widget.TextSegment{Text: "item", Style: widget.RichTextStyleInline}
	list := &widget.ListSegment{Items: []widget.RichTextSegment{listInner}, Ordered: true}
	list.SetStartNumber(3)

	clone := CloneRichTextSegments([]widget.RichTextSegment{top, para, link, list})

	top.Text = "mut-top"
	paraInner.Text = "mut-inner"
	link.URL.Host = "mutated.invalid"
	listInner.Text = "mut-item"
	list.SetStartNumber(9)

	clonedTop, ok := clone[0].(*widget.TextSegment)
	if !ok {
		t.Fatalf("unexpected clone type for top: %T", clone[0])
	}
	if clonedTop.Text != "top" {
		t.Fatalf("top segment should be independent copy, got %q", clonedTop.Text)
	}

	clonedPara, ok := clone[1].(*widget.ParagraphSegment)
	if !ok {
		t.Fatalf("unexpected clone type for paragraph: %T", clone[1])
	}
	clonedParaInner, ok := clonedPara.Texts[0].(*widget.TextSegment)
	if !ok {
		t.Fatalf("unexpected paragraph inner type: %T", clonedPara.Texts[0])
	}
	if clonedParaInner.Text != "inner" {
		t.Fatalf("paragraph inner segment should be independent copy, got %q", clonedParaInner.Text)
	}

	clonedLink, ok := clone[2].(*widget.HyperlinkSegment)
	if !ok {
		t.Fatalf("unexpected clone type for link: %T", clone[2])
	}
	if clonedLink.URL == nil || clonedLink.URL.Host != "example.org" {
		t.Fatalf("hyperlink URL should be independent copy, got %v", clonedLink.URL)
	}

	clonedList, ok := clone[3].(*widget.ListSegment)
	if !ok {
		t.Fatalf("unexpected clone type for list: %T", clone[3])
	}
	clonedListInner, ok := clonedList.Items[0].(*widget.TextSegment)
	if !ok {
		t.Fatalf("unexpected list inner type: %T", clonedList.Items[0])
	}
	if clonedListInner.Text != "item" {
		t.Fatalf("list inner segment should be independent copy, got %q", clonedListInner.Text)
	}
	if clonedList.StartNumber() != 3 {
		t.Fatalf("list start number should be independent copy, got %d", clonedList.StartNumber())
	}
}

func TestNewTooltipBubble_HasThemeShadow(t *testing.T) {
	app := fynetest.NewApp()
	defer app.Quit()

	bubble := NewTooltipBubble(widget.NewLabel("tooltip"))
	bg, ok := bubble.Objects[0].(*canvas.Rectangle)
	if !ok {
		t.Fatalf("expected *canvas.Rectangle background, got %T", bubble.Objects[0])
	}

	want := canvas.Shadow{
		Color:      app.Settings().Theme().Color(theme.ColorNameShadow, app.Settings().ThemeVariant()),
		BlurRadius: 14,
		Offset:     fyne.NewPos(0, 4),
	}
	if bg.Shadow != want {
		t.Fatalf("expected shadow %+v, got %+v", want, bg.Shadow)
	}
}

func TestTooltipBesidePosition(t *testing.T) {
	gap := theme.Padding()
	tests := []struct {
		name      string
		anchorPos fyne.Position
		anchor    fyne.Size
		popup     fyne.Size
		canvas    fyne.Size
		want      fyne.Position
	}{
		{
			name:      "right of the anchor, centred on it",
			anchorPos: fyne.NewPos(10, 100),
			anchor:    fyne.NewSize(46, 46),
			popup:     fyne.NewSize(80, 20),
			canvas:    fyne.NewSize(400, 300),
			want:      fyne.NewPos(10+46+gap, 113),
		},
		{
			name:      "falls back to the left",
			anchorPos: fyne.NewPos(300, 100),
			anchor:    fyne.NewSize(40, 40),
			popup:     fyne.NewSize(80, 20),
			canvas:    fyne.NewSize(400, 300),
			want:      fyne.NewPos(300-80-gap, 110),
		},
		{
			name:      "clamps the right edge when neither side has room",
			anchorPos: fyne.NewPos(50, 100),
			anchor:    fyne.NewSize(40, 40),
			popup:     fyne.NewSize(120, 20),
			canvas:    fyne.NewSize(150, 300),
			want:      fyne.NewPos(150-120-gap, 110),
		},
		{
			name:      "clamps the top edge",
			anchorPos: fyne.NewPos(10, 0),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(40, 40),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(10+20+gap, gap),
		},
		{
			name:      "clamps the bottom edge",
			anchorPos: fyne.NewPos(10, 190),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(40, 40),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(10+20+gap, 200-40-gap),
		},
		{
			name:      "popup larger than the layer",
			anchorPos: fyne.NewPos(10, 20),
			anchor:    fyne.NewSize(20, 10),
			popup:     fyne.NewSize(300, 300),
			canvas:    fyne.NewSize(200, 200),
			want:      fyne.NewPos(0, 0),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tooltipBesidePosition(tc.anchorPos, tc.anchor, tc.popup, tc.canvas)
			if got != tc.want {
				t.Fatalf("unexpected position: got %v want %v", got, tc.want)
			}
		})
	}
}

func TestHoverTooltipManagerShowBeside(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner := widget.NewLabel("icon")
	root := container.NewStack(container.NewHBox(container.NewVBox(owner)), layer)

	win := app.NewWindow("tooltip")
	win.SetContent(root)
	win.Resize(fyne.NewSize(320, 200))
	win.Show()

	manager.ShowBeside(owner, widget.NewLabel("tip"))
	if len(layer.Objects) != 1 {
		t.Fatalf("expected tooltip to be visible, got %d objects", len(layer.Objects))
	}
	ownerRight := app.Driver().AbsolutePositionForObject(owner).X -
		app.Driver().AbsolutePositionForObject(layer).X + owner.Size().Width
	if got := layer.Objects[0].Position().X; got < ownerRight {
		t.Fatalf("expected tooltip right of the owner: x=%v owner right=%v", got, ownerRight)
	}

	manager.Hide(owner)
	if len(layer.Objects) != 0 {
		t.Fatalf("expected tooltip to be hidden, got %d objects", len(layer.Objects))
	}
}

func TestHoverTooltipManagerExpiresUntilThePointerMoves(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner, other := widget.NewLabel("owner"), widget.NewLabel("other")
	win := app.NewWindow("tooltip")
	win.SetContent(container.NewStack(container.NewHBox(owner, other), layer))
	win.Resize(fyne.NewSize(320, 200))

	shows := 0
	show := func() {
		shows++
		manager.Show(owner, widget.NewLabel("tip"))
		manager.HideWhenIdle(owner)
	}
	show()
	if manager.idle == nil {
		t.Fatal("expected a timer for the tooltip")
	}
	manager.PointerMoved(owner, show)
	if shows != 1 || len(layer.Objects) != 1 || manager.idle == nil {
		t.Fatal("expected a move to keep the open tooltip")
	}

	manager.Expire()
	if len(layer.Objects) != 0 || manager.expired != owner || manager.idle != nil {
		t.Fatal("expected the owner's tooltip to be closed as expired")
	}
	manager.PointerMoved(other, show)
	if shows != 1 {
		t.Fatal("expected only the owner to show its tooltip again")
	}
	manager.PointerMoved(owner, show)
	if shows != 2 || len(layer.Objects) != 1 || manager.expired != nil {
		t.Fatal("expected a move to show the expired tooltip again")
	}

	// Leaving or using the owner forgets that its tooltip has expired.
	manager.Expire()
	manager.Hide(owner)
	manager.PointerMoved(owner, show)
	if shows != 2 || len(layer.Objects) != 0 || manager.idle != nil {
		t.Fatal("expected no tooltip after the owner was left")
	}
}

func TestHoverTooltipManagerUpdateKeepsIdleTime(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner, other := widget.NewLabel("owner"), widget.NewLabel("other")
	win := app.NewWindow("tooltip")
	win.SetContent(container.NewStack(container.NewHBox(owner, other), layer))
	win.Resize(fyne.NewSize(320, 200))

	manager.Update(owner, widget.NewLabel("tip"))
	if len(layer.Objects) != 0 {
		t.Fatal("expected an update not to open a tooltip")
	}
	manager.Show(owner, widget.NewLabel("tip"))
	manager.HideWhenIdle(owner)
	timer, run, bubble := manager.idle, manager.idleRun, layer.Objects[0]

	manager.Update(other, widget.NewLabel("tip"))
	if layer.Objects[0] != bubble {
		t.Fatal("expected only the owner to update its tooltip")
	}
	manager.Update(owner, widget.NewLabel("new tip"))
	if layer.Objects[0] == bubble {
		t.Fatal("expected the open tooltip to be replaced")
	}
	if manager.idle != timer || manager.idleRun != run {
		t.Fatal("expected an update to leave the idle timer alone")
	}

	manager.Expire()
	manager.Update(owner, widget.NewLabel("tip"))
	if len(layer.Objects) != 0 || manager.expired != owner {
		t.Fatal("expected an update not to reopen an expired tooltip")
	}
}

func TestHoverTooltipManagerShowForArea(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	layer := container.NewWithoutLayout()
	manager := NewHoverTooltipManager(layer)
	owner := widget.NewLabel("timeline")
	win := app.NewWindow("tooltip")
	win.SetContent(container.NewStack(owner, layer))
	win.Resize(fyne.NewSize(400, 300))
	at := func(x, y float32) fyne.Position {
		manager.ShowForArea(owner, widget.NewLabel("tip"), fyne.NewPos(x, y), fyne.NewSize(40, 20))
		if len(layer.Objects) != 1 {
			t.Fatalf("expected one tooltip, got %d", len(layer.Objects))
		}

		return layer.Objects[0].Position()
	}

	first := at(50, 40)
	if want := fyne.NewPos(50, 60+theme.Padding()); first != want {
		t.Fatalf("expected the tooltip below the area at %v, got %v", want, first)
	}
	// Another area of the same owner moves the tooltip.
	if second := at(120, 100); second != first.AddXY(70, 60) {
		t.Fatalf("expected the tooltip to follow the area, got %v", second)
	}
	// Without room below it goes above the area, not above the owner.
	bottom := at(50, 270)
	if height := layer.Objects[0].Size().Height; bottom.Y != 270-height-theme.Padding() {
		t.Fatalf("expected the tooltip above the area, got %v", bottom)
	}

	manager.Hide(owner)
	if len(layer.Objects) != 0 {
		t.Fatalf("expected the tooltip to be closed")
	}
}

func TestNewTooltipBubble_HasTheFaceOfTheDesign(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	bubble := NewTooltipBubble(widget.NewLabel("tooltip"))

	background, ok := bubble.Objects[0].(*canvas.Rectangle)
	if !ok {
		t.Fatalf("expected a background, got %T", bubble.Objects[0])
	}
	fill, _ := WindowColor(app.Settings().Theme(), ChatColorTooltip)
	border, _ := WindowColor(app.Settings().Theme(), ChatColorTooltipBorder)
	if background.FillColor != fill || background.StrokeColor != border || background.StrokeWidth != 1 {
		t.Fatalf("unexpected face: %+v", background)
	}
}

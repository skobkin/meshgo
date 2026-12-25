package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	sidebarWidth        float32 = 61 // with the divider
	sidebarDivider      float32 = 1
	sidebarTop          float32 = 11
	sidebarBottom       float32 = 14
	sidebarGap          float32 = 5
	sidebarConnIconSize float32 = 32
)

var sidebarTabLabels = map[string]string{
	"Node": "Node settings",
	"App":  "App settings",
}

type sidebarLayout struct {
	left       *fyne.Container
	rightStack *fyne.Container
	applyTheme func(fyne.ThemeVariant)
	switchTab  func(name string)
	nav        map[string]*widgets.IconNavButton
	update     *widgets.IconNavButton
}

func buildSidebarLayout(
	initialVariant fyne.ThemeVariant,
	tabContent map[string]fyne.CanvasObject,
	order []string,
	tabIcons map[string]resources.UIIcon,
	updateButton *widgets.IconNavButton,
	sidebarConnIcon *widget.Icon,
) sidebarLayout {
	rightStack := container.NewStack()
	for _, key := range order {
		tab := tabContent[key]
		if tab == nil {
			continue
		}
		rightStack.Add(tab)
		tab.Hide()
	}

	active := ""
	for _, name := range order {
		if tabContent[name] == nil {
			continue
		}
		active = name
		tabContent[name].Show()

		break
	}

	variant := initialVariant
	navButtons := make(map[string]*widgets.IconNavButton, len(order))
	updateNavSelection := func() {
		for name, button := range navButtons {
			selected := name == active && !button.Disabled()
			icon := tabIcons[name]
			if selected {
				icon += "_selected"
			}
			button.SetSelected(selected)
			button.SetIcon(resources.UIIconResource(icon, variant))
		}
	}

	switchTab := func(name string) {
		if name == active {
			return
		}

		current := tabContent[active]
		next := tabContent[name]
		if current == nil || next == nil {
			return
		}

		appLogger.Debug("switching sidebar tab", "from", active, "to", name)
		hideTab(current)
		active = name
		next.Show()
		if onShow, ok := next.(interface{ OnShow() }); ok {
			onShow.OnShow()
		}
		updateNavSelection()
		rightStack.Refresh()
	}

	column := &sidebarColumn{
		surface:  newSidebarSurface(),
		update:   updateButton,
		connIcon: sidebarConnIcon,
	}
	objects := []fyne.CanvasObject{column.surface}
	for _, name := range order {
		nameCopy := name
		button := widgets.NewIconNavButton(nil, func() {
			switchTab(nameCopy)
		})
		label := sidebarTabLabels[name]
		if label == "" {
			label = name
		}
		button.SetLabel(label)
		navButtons[name] = button
		column.buttons = append(column.buttons, button)
		objects = append(objects, button)
	}
	updateNavSelection()
	left := container.New(column, append(objects, updateButton, sidebarConnIcon)...)

	applyTheme := func(next fyne.ThemeVariant) {
		variant = next
		updateNavSelection()
		// An open tooltip would keep the old theme's colors.
		for _, button := range navButtons {
			button.HideTooltip()
		}
		updateButton.HideTooltip()
	}

	return sidebarLayout{
		left:       left,
		rightStack: rightStack,
		applyTheme: applyTheme,
		switchTab:  switchTab,
		nav:        navButtons,
		update:     updateButton,
	}
}

// hideTab hides a tab, dropping the focus if that was inside it: a hidden widget
// would keep taking keys.
func hideTab(tab fyne.CanvasObject) {
	driver := fyne.CurrentApp().Driver()
	cnv := driver.CanvasForObject(tab)
	if cnv == nil {
		tab.Hide()

		return
	}
	// A position is only found for an object in a visible tree, so losing it
	// means the object was inside the tab.
	focused, ok := cnv.Focused().(fyne.CanvasObject)
	inView := ok && !driver.AbsolutePositionForObject(focused).IsZero()
	tab.Hide()
	if inView && driver.AbsolutePositionForObject(focused).IsZero() {
		cnv.Unfocus()
	}
}

// SetTooltips sets where the sidebar buttons show their names.
func (s sidebarLayout) SetTooltips(manager *widgets.HoverTooltipManager) {
	for _, button := range s.nav {
		button.SetTooltips(manager)
	}
	if s.update != nil {
		s.update.SetTooltips(manager)
	}
}

func (s sidebarLayout) SwitchTab(name string) {
	if s.switchTab != nil {
		s.switchTab(name)
	}
}

// sidebarColumn puts the tab buttons at the top and the update button and
// connection icon at the bottom.
type sidebarColumn struct {
	surface  fyne.CanvasObject
	buttons  []*widgets.IconNavButton
	update   *widgets.IconNavButton
	connIcon fyne.CanvasObject
}

func (c *sidebarColumn) MinSize(_ []fyne.CanvasObject) fyne.Size {
	height := sidebarTop + sidebarConnIconSize + sidebarBottom
	for _, button := range c.buttons {
		height += button.MinSize().Height + sidebarGap
	}
	if c.update.Visible() {
		height += c.update.MinSize().Height + sidebarGap
	}

	return fyne.NewSize(sidebarWidth, height)
}

func (c *sidebarColumn) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	c.surface.Move(fyne.NewPos(0, 0))
	c.surface.Resize(size)

	y := sidebarTop
	for _, button := range c.buttons {
		button.Resize(button.MinSize())
		button.Move(fyne.NewPos(widgets.NavButtonInset, y))
		y += button.MinSize().Height + sidebarGap
	}

	y = size.Height - sidebarBottom - sidebarConnIconSize
	c.connIcon.Resize(fyne.NewSquareSize(sidebarConnIconSize))
	c.connIcon.Move(fyne.NewPos((sidebarWidth-sidebarDivider-sidebarConnIconSize)/2, y))
	// Placed even while hidden: showing it doesn't lay out its parent again.
	c.update.Resize(c.update.MinSize())
	c.update.Move(fyne.NewPos(widgets.NavButtonInset, y-sidebarGap-c.update.MinSize().Height))
}

// sidebarSurface is the sidebar background with the divider on its right.
type sidebarSurface struct {
	widget.BaseWidget
}

func newSidebarSurface() *sidebarSurface {
	s := &sidebarSurface{}
	s.ExtendBaseWidget(s)

	return s
}

func (s *sidebarSurface) CreateRenderer() fyne.WidgetRenderer {
	r := &sidebarSurfaceRenderer{
		surface:    s,
		background: canvas.NewRectangle(color.Transparent),
		divider:    canvas.NewRectangle(color.Transparent),
	}
	r.Refresh()

	return r
}

type sidebarSurfaceRenderer struct {
	surface    *sidebarSurface
	background *canvas.Rectangle
	divider    *canvas.Rectangle
}

func (r *sidebarSurfaceRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)
	r.divider.Move(fyne.NewPos(size.Width-sidebarDivider, 0))
	r.divider.Resize(fyne.NewSize(sidebarDivider, size.Height))
}

func (r *sidebarSurfaceRenderer) MinSize() fyne.Size {
	return fyne.NewSize(sidebarDivider, 0)
}

func (r *sidebarSurfaceRenderer) Refresh() {
	th := r.surface.Theme()
	r.background.FillColor, _ = widgets.WindowColor(th, widgets.WindowColorSidebar)
	r.divider.FillColor, _ = widgets.WindowColor(th, widgets.WindowColorDivider)
	r.background.Refresh()
	r.divider.Refresh()
}

func (r *sidebarSurfaceRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.background, r.divider}
}

func (r *sidebarSurfaceRenderer) Destroy() {}

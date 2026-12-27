package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	aboutLogoMarkSize float32 = 64
	aboutLogoGap      float32 = 12
	aboutLogoTextSize float32 = 36
)

// aboutLogo is the mark of the application icon with its name. All of it is a link.
type aboutLogo struct {
	widget.BaseWidget

	icon    config.ApplicationIcon
	variant fyne.ThemeVariant
	onTap   func()
}

var (
	_ fyne.Tappable   = (*aboutLogo)(nil)
	_ fyne.Accessible = (*aboutLogo)(nil)
)

func newAboutLogo(icon config.ApplicationIcon, variant fyne.ThemeVariant, onTap func()) *aboutLogo {
	l := &aboutLogo{icon: icon, variant: variant, onTap: onTap}
	l.ExtendBaseWidget(l)

	return l
}

func (l *aboutLogo) SetIcon(icon config.ApplicationIcon) {
	l.icon = icon
	l.Refresh()
}

func (l *aboutLogo) ApplyTheme(variant fyne.ThemeVariant) {
	l.variant = variant
	l.Refresh()
}

func (l *aboutLogo) Tapped(*fyne.PointEvent) {
	if l.onTap != nil {
		l.onTap()
	}
}

func (l *aboutLogo) AccessibilityLabel() string { return "MeshGo source code" }

func (l *aboutLogo) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleLink }

func (l *aboutLogo) CreateRenderer() fyne.WidgetRenderer {
	name := canvas.NewText("MeshGo", color.Transparent)
	name.TextSize = aboutLogoTextSize
	name.TextStyle = fyne.TextStyle{Bold: true}
	r := &aboutLogoRenderer{logo: l, mark: &canvas.Image{FillMode: canvas.ImageFillContain}, name: name}
	r.Refresh()

	return r
}

type aboutLogoRenderer struct {
	logo *aboutLogo
	mark *canvas.Image
	name *canvas.Text
}

func (r *aboutLogoRenderer) Destroy() {}

func (r *aboutLogoRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.mark, r.name}
}

func (r *aboutLogoRenderer) MinSize() fyne.Size {
	name := r.name.MinSize()

	return fyne.NewSize(r.inset()+aboutLogoMarkSize+aboutLogoGap+name.Width, max(aboutLogoMarkSize, name.Height))
}

// inset lines the mark up with the text of the labels below.
func (r *aboutLogoRenderer) inset() float32 { return r.logo.Theme().Size(theme.SizeNameInnerPadding) }

func (r *aboutLogoRenderer) Layout(size fyne.Size) {
	r.mark.Resize(fyne.NewSquareSize(aboutLogoMarkSize))
	r.mark.Move(fyne.NewPos(r.inset(), (size.Height-aboutLogoMarkSize)/2))
	name := r.name.MinSize()
	r.name.Resize(name)
	r.name.Move(fyne.NewPos(r.inset()+aboutLogoMarkSize+aboutLogoGap, (size.Height-name.Height)/2))
}

func (r *aboutLogoRenderer) Refresh() {
	r.mark.Resource = resources.AppIconResource(r.logo.icon, r.logo.variant)
	r.name.Color = nodeThemeColor(r.logo.Theme(), widgets.WindowColorText)
	r.mark.Refresh()
	r.name.Refresh()
}

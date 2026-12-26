package widgets

import (
	"hash/fnv"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Color names of the shared window surfaces, next to Fyne's own. Only
// WindowColor knows them, so they don't work with Fyne's widgets.
const (
	WindowColorContent       fyne.ThemeColorName = "meshgoWindowContent"
	WindowColorHeader        fyne.ThemeColorName = "meshgoWindowHeader"
	WindowColorSidebar       fyne.ThemeColorName = "meshgoWindowSidebar"
	WindowColorDivider       fyne.ThemeColorName = "meshgoWindowDivider"
	WindowColorText          fyne.ThemeColorName = "meshgoWindowText"
	WindowColorMuted         fyne.ThemeColorName = "meshgoWindowMuted"
	WindowColorAccent        fyne.ThemeColorName = "meshgoWindowAccent"
	WindowColorSelected      fyne.ThemeColorName = "meshgoWindowSelected"
	WindowColorHover         fyne.ThemeColorName = "meshgoWindowHover"
	WindowColorDisabled      fyne.ThemeColorName = "meshgoWindowDisabled"
	WindowColorFocusBorder   fyne.ThemeColorName = "meshgoWindowFocusBorder"
	WindowColorButton        fyne.ThemeColorName = "meshgoWindowButton"
	WindowColorButtonBorder  fyne.ThemeColorName = "meshgoWindowButtonBorder"
	WindowColorProgressTrack fyne.ThemeColorName = "meshgoWindowProgressTrack"
	WindowColorGood          fyne.ThemeColorName = "meshgoWindowGood"
	WindowColorWarn          fyne.ThemeColorName = "meshgoWindowWarn"
	WindowColorBad           fyne.ThemeColorName = "meshgoWindowBad"
	WindowColorLocalBorder   fyne.ThemeColorName = "meshgoWindowLocalBorder"
)

// Color names of the chats, known to WindowColor only too.
const (
	ChatColorBackground    fyne.ThemeColorName = "meshgoChatBackground"
	ChatColorBubbleIn      fyne.ThemeColorName = "meshgoChatBubbleIn"
	ChatColorBubbleOut     fyne.ThemeColorName = "meshgoChatBubbleOut"
	ChatColorQuoteIn       fyne.ThemeColorName = "meshgoChatQuoteIn"
	ChatColorQuoteOut      fyne.ThemeColorName = "meshgoChatQuoteOut"
	ChatColorMetaOut       fyne.ThemeColorName = "meshgoChatMetaOut" // also the selected chat's preview
	ChatColorChip          fyne.ThemeColorName = "meshgoChatChip"
	ChatColorChipBorder    fyne.ThemeColorName = "meshgoChatChipBorder"
	ChatColorSignalDim     fyne.ThemeColorName = "meshgoChatSignalDim" // unlit signal bar
	ChatColorInput         fyne.ThemeColorName = "meshgoChatInput"
	ChatColorSend          fyne.ThemeColorName = "meshgoChatSend"
	ChatColorSendIcon      fyne.ThemeColorName = "meshgoChatSendIcon"
	ChatColorNotice        fyne.ThemeColorName = "meshgoChatNotice"
	ChatColorTooltip       fyne.ThemeColorName = "meshgoChatTooltip"
	ChatColorTooltipBorder fyne.ThemeColorName = "meshgoChatTooltipBorder"
	ChatColorDialog        fyne.ThemeColorName = "meshgoChatDialog"
	ChatColorDialogBorder  fyne.ThemeColorName = "meshgoChatDialogBorder"
	ChatColorDialogLine    fyne.ThemeColorName = "meshgoChatDialogLine"
	ChatColorDialogButton  fyne.ThemeColorName = "meshgoChatDialogButton"
	ChatColorDialogOutline fyne.ThemeColorName = "meshgoChatDialogOutline" // of the dialog's button
	ChatColorAuthor1       fyne.ThemeColorName = "meshgoChatAuthor1"
	ChatColorAuthor2       fyne.ThemeColorName = "meshgoChatAuthor2"
	ChatColorAuthor3       fyne.ThemeColorName = "meshgoChatAuthor3"
	ChatColorAuthor4       fyne.ThemeColorName = "meshgoChatAuthor4"
)

var chatAuthorColors = [...]fyne.ThemeColorName{
	ChatColorAuthor1, ChatColorAuthor2, ChatColorAuthor3, ChatColorAuthor4,
}

// ChatAuthorColor picks a sender's color from the node ID, so a node keeps it
// across restarts and renames.
func ChatAuthorColor(nodeID string) fyne.ThemeColorName {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(strings.ToLower(strings.TrimSpace(nodeID))))

	return chatAuthorColors[hash.Sum32()%uint32(len(chatAuthorColors))]
}

var windowColors = map[fyne.ThemeColorName]struct{ dark, light color.NRGBA }{
	WindowColorContent:       {opaque(0x19, 0x1f, 0x27), opaque(0xfc, 0xfd, 0xff)},
	WindowColorHeader:        {opaque(0x20, 0x2a, 0x35), opaque(0xef, 0xf4, 0xfa)},
	WindowColorSidebar:       {opaque(0x14, 0x1a, 0x21), opaque(0xf3, 0xf6, 0xfb)},
	WindowColorDivider:       {opaque(0x30, 0x3e, 0x4e), opaque(0xcb, 0xd6, 0xe2)},
	WindowColorText:          {opaque(0xed, 0xf3, 0xfa), opaque(0x15, 0x28, 0x3b)},
	WindowColorMuted:         {opaque(0xa2, 0xb5, 0xca), opaque(0x4c, 0x64, 0x7c)},
	WindowColorAccent:        {opaque(0x79, 0xba, 0xff), opaque(0x16, 0x5f, 0xa8)},
	WindowColorSelected:      {opaque(0x1e, 0x30, 0x45), opaque(0xdc, 0xec, 0xff)},
	WindowColorHover:         {opaque(0x20, 0x2a, 0x35), opaque(0xe9, 0xf0, 0xf7)},
	WindowColorDisabled:      {opaque(0x59, 0x68, 0x78), opaque(0x9a, 0xaa, 0xba)},
	WindowColorFocusBorder:   {opaque(0x79, 0xba, 0xff), opaque(0x16, 0x5f, 0xa8)},
	WindowColorButton:        {opaque(0x1e, 0x30, 0x45), opaque(0xdc, 0xec, 0xff)},
	WindowColorButtonBorder:  {opaque(0x41, 0x66, 0x88), opaque(0x9d, 0xbd, 0xe0)},
	WindowColorProgressTrack: {opaque(0x42, 0x51, 0x65), opaque(0xcb, 0xd6, 0xe2)},
	WindowColorGood:          {opaque(0x56, 0xe4, 0xae), opaque(0x08, 0x70, 0x4e)},
	WindowColorWarn:          {opaque(0xff, 0xc1, 0x65), opaque(0x92, 0x50, 0x00)},
	WindowColorBad:           {opaque(0xff, 0x88, 0x86), opaque(0xae, 0x34, 0x34)},
	WindowColorLocalBorder:   {opaque(0x41, 0x67, 0x8f), opaque(0x9d, 0xbd, 0xe0)},

	ChatColorBackground:    {opaque(0x11, 0x17, 0x1f), opaque(0xe8, 0xef, 0xf6)},
	ChatColorBubbleIn:      {opaque(0x23, 0x2e, 0x3b), opaque(0xff, 0xff, 0xff)},
	ChatColorBubbleOut:     {opaque(0x20, 0x3e, 0x61), opaque(0xcd, 0xe5, 0xff)},
	ChatColorQuoteIn:       {opaque(0x1c, 0x26, 0x32), opaque(0xe9, 0xf0, 0xf7)},
	ChatColorQuoteOut:      {opaque(0x1b, 0x35, 0x53), opaque(0xc7, 0xe0, 0xfa)},
	ChatColorMetaOut:       {opaque(0xb7, 0xd7, 0xff), opaque(0x21, 0x4d, 0x78)},
	ChatColorChip:          {opaque(0x1b, 0x24, 0x30), opaque(0xf4, 0xf7, 0xfb)},
	ChatColorChipBorder:    {opaque(0x41, 0x51, 0x64), opaque(0xc2, 0xcf, 0xdd)},
	ChatColorSignalDim:     {opaque(0x69, 0x56, 0x42), opaque(0xe4, 0xd4, 0xc1)},
	ChatColorInput:         {opaque(0x14, 0x1a, 0x21), opaque(0xf3, 0xf6, 0xfb)},
	ChatColorSend:          {opaque(0x29, 0x65, 0xd9), opaque(0x29, 0x65, 0xd9)},
	ChatColorSendIcon:      {opaque(0xff, 0xff, 0xff), opaque(0xff, 0xff, 0xff)},
	ChatColorNotice:        {opaque(0x37, 0x26, 0x2d), opaque(0xfb, 0xea, 0xea)},
	ChatColorTooltip:       {opaque(0x29, 0x37, 0x47), opaque(0xff, 0xff, 0xff)},
	ChatColorTooltipBorder: {opaque(0x45, 0x58, 0x6b), opaque(0xc2, 0xcf, 0xdd)},
	ChatColorDialog:        {opaque(0x20, 0x2b, 0x38), opaque(0xff, 0xff, 0xff)},
	ChatColorDialogBorder:  {opaque(0x48, 0x59, 0x72), opaque(0xc2, 0xcf, 0xdd)},
	ChatColorDialogLine:    {opaque(0x43, 0x53, 0x66), opaque(0xcb, 0xd6, 0xe2)},
	ChatColorDialogButton:  {opaque(0x30, 0x3e, 0x4e), opaque(0xe9, 0xf0, 0xf7)},
	ChatColorDialogOutline: {opaque(0x4a, 0x5a, 0x71), opaque(0xc2, 0xcf, 0xdd)},
	ChatColorAuthor1:       {opaque(0x79, 0xba, 0xff), opaque(0x16, 0x5f, 0xa8)},
	ChatColorAuthor2:       {opaque(0x56, 0xe4, 0xae), opaque(0x08, 0x70, 0x4e)},
	ChatColorAuthor3:       {opaque(0xc3, 0xa4, 0xff), opaque(0x69, 0x43, 0xac)},
	ChatColorAuthor4:       {opaque(0xff, 0xc1, 0x65), opaque(0x92, 0x50, 0x00)},
}

// WindowColor resolves a window color name; false means the name is not one.
func WindowColor(th fyne.Theme, name fyne.ThemeColorName) (color.Color, bool) {
	own, ok := windowColors[name]
	if !ok {
		return nil, false
	}
	if IsDarkTheme(th) {
		return own.dark, true
	}

	return own.light, true
}

// IsDarkTheme goes by the background's luminance, because a theme variant
// doesn't have to be either dark or light.
func IsDarkTheme(th fyne.Theme) bool {
	background := th.Color(theme.ColorNameBackground, fyne.CurrentApp().Settings().ThemeVariant())
	r, g, b, _ := background.RGBA()

	return 299*r+587*g+114*b < 1000*0x8000
}

func opaque(r, g, b uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}
}

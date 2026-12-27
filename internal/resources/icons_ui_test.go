package resources

import (
	"bytes"
	"image/color"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

var allUIIcons = []UIIcon{
	UIIconChats,
	UIIconChatsSelected,
	UIIconNodes,
	UIIconNodesSelected,
	UIIconMap,
	UIIconMapSelected,
	UIIconNodeSettings,
	UIIconNodeSettingsSelected,
	UIIconAppSettings,
	UIIconAppSettingsSelected,
	UIIconConnected,
	UIIconDisconnected,
	UIIconConnecting,
	UIIconPaused,
	UIIconNodeConnecting,
	UIIconNodeReconnecting,
	UIIconMQTTProxyConnecting,
	UIIconMQTTProxyConnected,
	UIIconMQTTProxyLimited,
	UIIconMQTTProxyRetrying,
	UIIconMQTTProxyFailed,
	UIIconNodeConnectedIdle,
	UIIconNodeConnectedActive,
	UIIconNodeSyncingIdle,
	UIIconNodeSyncingActive,
	UIIconMQTTProxyConnectedIdle,
	UIIconMQTTProxyConnectedActive,
	UIIconNotConfigured,
	UIIconMapNodeMarker,
	UIIconUpdateAvailable,
	UIIconCloudUpload,
	UIIconCloudDownload,
	UIIconLockGreen,
	UIIconLockYellow,
	UIIconLockRed,
	UIIconLockRedWarning,
	UIIconSpeakerMute,
	UIIconBadgePrimary,
}

func TestUIIconResource_AllIconsMappedForBothVariants(t *testing.T) {
	if len(allUIIcons) != len(uiDarkIconResources) || len(allUIIcons) != len(uiLightIconResources) {
		t.Fatalf("icon list is out of date: %d listed, %d dark, %d light",
			len(allUIIcons), len(uiDarkIconResources), len(uiLightIconResources))
	}
	// These have one artwork for both themes.
	sameInBoth := map[UIIcon]bool{UIIconMapNodeMarker: true, UIIconSpeakerMute: true}

	for _, icon := range allUIIcons {
		dark := UIIconResource(icon, theme.VariantDark)
		light := UIIconResource(icon, theme.VariantLight)
		if dark == nil || light == nil {
			t.Fatalf("expected %s icon resource for both variants", icon)
		}
		if dark.Name() == light.Name() {
			t.Errorf("%s: expected distinct resource names, got %q", icon, dark.Name())
		}
		if !sameInBoth[icon] && bytes.Equal(dark.Content(), light.Content()) {
			t.Errorf("%s: expected dark and light artwork to differ", icon)
		}
	}
}

func TestUIIconResource_ServesItsOwnArtwork(t *testing.T) {
	for dir, variant := range map[string]fyne.ThemeVariant{"dark": theme.VariantDark, "light": theme.VariantLight} {
		for _, icon := range allUIIcons {
			// Derived from another icon, without a file of its own.
			if icon == UIIconNotConfigured {
				continue
			}
			want, err := fs.ReadFile(os.DirFS("ui"), dir+"/"+string(icon)+".svg")
			if err != nil {
				t.Fatalf("read artwork: %v", err)
			}
			if !bytes.Equal(UIIconResource(icon, variant).Content(), want) {
				t.Errorf("%s (%s): registered with other artwork", icon, dir)
			}
		}
	}
}

func TestUIIconResource_SelectedDiffersFromNormal(t *testing.T) {
	pairs := map[UIIcon]UIIcon{
		UIIconChats:        UIIconChatsSelected,
		UIIconNodes:        UIIconNodesSelected,
		UIIconMap:          UIIconMapSelected,
		UIIconNodeSettings: UIIconNodeSettingsSelected,
		UIIconAppSettings:  UIIconAppSettingsSelected,
	}
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		for normal, selected := range pairs {
			if bytes.Equal(UIIconResource(normal, variant).Content(), UIIconResource(selected, variant).Content()) {
				t.Errorf("%s (variant %d): selected artwork equals the normal one", normal, variant)
			}
		}
	}
}

func TestUIIconResource_NotConfiguredIsMutedDisconnectedGlyph(t *testing.T) {
	for _, tc := range []struct {
		variant fyne.ThemeVariant
		bad     string
		muted   string
	}{
		{variant: theme.VariantDark, bad: "#ff8886", muted: "#a2b5ca"},
		{variant: theme.VariantLight, bad: "#ae3434", muted: "#4c647c"},
	} {
		got := UIIconResource(UIIconNotConfigured, tc.variant).Content()
		disconnected := UIIconResource(UIIconDisconnected, tc.variant).Content()
		want := bytes.ReplaceAll(disconnected, []byte(tc.bad), []byte(tc.muted))
		if !bytes.Equal(got, want) || bytes.Contains(got, []byte(tc.bad)) || !bytes.Contains(got, []byte(tc.muted)) {
			t.Errorf("variant %d: unexpected artwork: %s", tc.variant, got)
		}
	}
}

func TestRecoloredIcon(t *testing.T) {
	icons := []UIIcon{
		UIIconChats, UIIconChatsSelected,
		UIIconNodes, UIIconNodesSelected,
		UIIconMap, UIIconMapSelected,
		UIIconNodeSettings, UIIconNodeSettingsSelected,
		UIIconAppSettings, UIIconAppSettingsSelected,
		UIIconUpdateAvailable,
	}
	colorAttr := regexp.MustCompile(`(?:stroke|fill)="[^"]*"`)
	first := color.NRGBA{R: 0x59, G: 0x68, B: 0x78, A: 0xff}
	second := color.NRGBA{R: 0x9a, G: 0xaa, B: 0xba, A: 0xff}

	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		for _, icon := range icons {
			src := UIIconResource(icon, variant)
			got := RecoloredIcon(src, first)
			if bytes.Equal(got.Content(), src.Content()) {
				t.Errorf("%s (variant %d): artwork is unchanged", icon, variant)
			}
			for _, attr := range colorAttr.FindAllString(string(got.Content()), -1) {
				if attr != `stroke="#596878"` && attr != `fill="none"` {
					t.Errorf("%s (variant %d): unexpected %s", icon, variant, attr)
				}
			}
			other := RecoloredIcon(src, second)
			if got.Name() == other.Name() {
				t.Errorf("%s: both colours are named %q", icon, got.Name())
			}
			if !strings.Contains(got.Name(), src.Name()) || !strings.Contains(got.Name(), "596878") {
				t.Errorf("%s: name %q lacks the source name or the colour", icon, got.Name())
			}
		}
	}

	if got := RecoloredIcon(nil, first); got != nil {
		t.Errorf("expected nil for no icon, got %q", got.Name())
	}
}

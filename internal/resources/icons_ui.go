package resources

import (
	"fmt"
	"image/color"
	"regexp"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// UIIcon identifies sidebar/status icon resources.
type UIIcon string

const (
	UIIconChats                    UIIcon = "chats"
	UIIconChatsSelected            UIIcon = "chats_selected"
	UIIconNodes                    UIIcon = "nodes"
	UIIconNodesSelected            UIIcon = "nodes_selected"
	UIIconMap                      UIIcon = "map"
	UIIconMapSelected              UIIcon = "map_selected"
	UIIconNodeSettings             UIIcon = "node_settings"
	UIIconNodeSettingsSelected     UIIcon = "node_settings_selected"
	UIIconAppSettings              UIIcon = "app_settings"
	UIIconAppSettingsSelected      UIIcon = "app_settings_selected"
	UIIconConnected                UIIcon = "connected"
	UIIconDisconnected             UIIcon = "disconnected"
	UIIconConnecting               UIIcon = "connecting"
	UIIconPaused                   UIIcon = "paused"
	UIIconNodeConnecting           UIIcon = "node_connecting"
	UIIconNodeReconnecting         UIIcon = "node_reconnecting"
	UIIconMQTTProxyConnecting      UIIcon = "mqtt_proxy_connecting"
	UIIconMQTTProxyConnected       UIIcon = "mqtt_proxy_connected"
	UIIconMQTTProxyLimited         UIIcon = "mqtt_proxy_limited"
	UIIconMQTTProxyRetrying        UIIcon = "mqtt_proxy_retrying"
	UIIconMQTTProxyFailed          UIIcon = "mqtt_proxy_failed"
	UIIconNodeConnectedIdle        UIIcon = "node_connected_idle"
	UIIconNodeConnectedActive      UIIcon = "node_connected_active"
	UIIconNodeSyncingIdle          UIIcon = "node_syncing_idle"
	UIIconNodeSyncingActive        UIIcon = "node_syncing_active"
	UIIconMQTTProxyConnectedIdle   UIIcon = "mqtt_proxy_connected_idle"
	UIIconMQTTProxyConnectedActive UIIcon = "mqtt_proxy_connected_active"
	UIIconNotConfigured            UIIcon = "not_configured"
	UIIconMapNodeMarker            UIIcon = "map_node_marker"
	UIIconUpdateAvailable          UIIcon = "update_available"
	UIIconCloudUpload              UIIcon = "cloud_upload"
	UIIconCloudDownload            UIIcon = "cloud_download"
	UIIconLockGreen                UIIcon = "lock_green"
	UIIconLockYellow               UIIcon = "lock_yellow"
	UIIconLockRed                  UIIcon = "lock_red"
	UIIconLockRedWarning           UIIcon = "lock_red_warning"
	UIIconSpeakerMute              UIIcon = "speaker_mute"
	UIIconBadgePrimary             UIIcon = "badge_primary"
)

var uiDarkIconResources = map[UIIcon]fyne.Resource{
	UIIconChats:                    fyne.NewStaticResource("resources/ui/dark/chats.svg", uiDarkChats),
	UIIconChatsSelected:            fyne.NewStaticResource("resources/ui/dark/chats_selected.svg", uiDarkChatsSelected),
	UIIconNodes:                    fyne.NewStaticResource("resources/ui/dark/nodes.svg", uiDarkNodes),
	UIIconNodesSelected:            fyne.NewStaticResource("resources/ui/dark/nodes_selected.svg", uiDarkNodesSelected),
	UIIconMap:                      fyne.NewStaticResource("resources/ui/dark/map.svg", uiDarkMap),
	UIIconMapSelected:              fyne.NewStaticResource("resources/ui/dark/map_selected.svg", uiDarkMapSelected),
	UIIconNodeSettings:             fyne.NewStaticResource("resources/ui/dark/node_settings.svg", uiDarkNodeSettings),
	UIIconNodeSettingsSelected:     fyne.NewStaticResource("resources/ui/dark/node_settings_selected.svg", uiDarkNodeSettingsSelected),
	UIIconAppSettings:              fyne.NewStaticResource("resources/ui/dark/app_settings.svg", uiDarkAppSettings),
	UIIconAppSettingsSelected:      fyne.NewStaticResource("resources/ui/dark/app_settings_selected.svg", uiDarkAppSettingsSelected),
	UIIconConnected:                fyne.NewStaticResource("resources/ui/dark/connected.svg", uiDarkConnected),
	UIIconDisconnected:             fyne.NewStaticResource("resources/ui/dark/disconnected.svg", uiDarkDisconnected),
	UIIconConnecting:               fyne.NewStaticResource("resources/ui/dark/connecting.svg", uiDarkConnecting),
	UIIconNodeConnecting:           fyne.NewStaticResource("resources/ui/dark/node_connecting.svg", uiDarkNodeConnecting),
	UIIconNodeReconnecting:         fyne.NewStaticResource("resources/ui/dark/node_reconnecting.svg", uiDarkNodeReconnecting),
	UIIconMQTTProxyConnecting:      fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_connecting.svg", uiDarkMQTTProxyConnecting),
	UIIconMQTTProxyConnected:       fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_connected.svg", uiDarkMQTTProxyConnected),
	UIIconMQTTProxyLimited:         fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_limited.svg", uiDarkMQTTProxyLimited),
	UIIconMQTTProxyRetrying:        fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_retrying.svg", uiDarkMQTTProxyRetrying),
	UIIconMQTTProxyFailed:          fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_failed.svg", uiDarkMQTTProxyFailed),
	UIIconNodeConnectedIdle:        fyne.NewStaticResource("resources/ui/dark/node_connected_idle.svg", uiDarkNodeConnectedIdle),
	UIIconNodeConnectedActive:      fyne.NewStaticResource("resources/ui/dark/node_connected_active.svg", uiDarkNodeConnectedActive),
	UIIconNodeSyncingIdle:          fyne.NewStaticResource("resources/ui/dark/node_syncing_idle.svg", uiDarkNodeSyncingIdle),
	UIIconNodeSyncingActive:        fyne.NewStaticResource("resources/ui/dark/node_syncing_active.svg", uiDarkNodeSyncingActive),
	UIIconMQTTProxyConnectedIdle:   fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_connected_idle.svg", uiDarkMQTTProxyConnectedIdle),
	UIIconMQTTProxyConnectedActive: fyne.NewStaticResource("resources/ui/dark/mqtt_proxy_connected_active.svg", uiDarkMQTTProxyConnectedActive),
	UIIconPaused:                   fyne.NewStaticResource("resources/ui/dark/paused.svg", uiDarkPaused),
	UIIconNotConfigured: RecoloredIcon(
		fyne.NewStaticResource("resources/ui/dark/disconnected.svg", uiDarkDisconnected),
		color.NRGBA{R: 0xa2, G: 0xb5, B: 0xca, A: 0xff},
	),
	UIIconMapNodeMarker:   fyne.NewStaticResource("resources/ui/dark/map_node_marker.svg", uiDarkMapNodeMarker),
	UIIconUpdateAvailable: fyne.NewStaticResource("resources/ui/dark/update_available.svg", uiDarkUpdateAvailable),
	UIIconCloudUpload:     fyne.NewStaticResource("resources/ui/dark/cloud_upload.svg", uiDarkCloudUpload),
	UIIconCloudDownload:   fyne.NewStaticResource("resources/ui/dark/cloud_download.svg", uiDarkCloudDownload),
	UIIconLockGreen:       fyne.NewStaticResource("resources/ui/dark/lock_green.svg", uiDarkLockGreen),
	UIIconLockYellow:      fyne.NewStaticResource("resources/ui/dark/lock_yellow.svg", uiDarkLockYellow),
	UIIconLockRed:         fyne.NewStaticResource("resources/ui/dark/lock_red.svg", uiDarkLockRed),
	UIIconLockRedWarning:  fyne.NewStaticResource("resources/ui/dark/lock_red_warning.svg", uiDarkLockRedWarning),
	UIIconSpeakerMute:     fyne.NewStaticResource("resources/ui/dark/speaker_mute.svg", uiDarkSpeakerMute),
	UIIconBadgePrimary:    fyne.NewStaticResource("resources/ui/dark/badge_primary.svg", uiDarkBadgePrimary),
}

var uiLightIconResources = map[UIIcon]fyne.Resource{
	UIIconChats:                    fyne.NewStaticResource("resources/ui/light/chats.svg", uiLightChats),
	UIIconChatsSelected:            fyne.NewStaticResource("resources/ui/light/chats_selected.svg", uiLightChatsSelected),
	UIIconNodes:                    fyne.NewStaticResource("resources/ui/light/nodes.svg", uiLightNodes),
	UIIconNodesSelected:            fyne.NewStaticResource("resources/ui/light/nodes_selected.svg", uiLightNodesSelected),
	UIIconMap:                      fyne.NewStaticResource("resources/ui/light/map.svg", uiLightMap),
	UIIconMapSelected:              fyne.NewStaticResource("resources/ui/light/map_selected.svg", uiLightMapSelected),
	UIIconNodeSettings:             fyne.NewStaticResource("resources/ui/light/node_settings.svg", uiLightNodeSettings),
	UIIconNodeSettingsSelected:     fyne.NewStaticResource("resources/ui/light/node_settings_selected.svg", uiLightNodeSettingsSelected),
	UIIconAppSettings:              fyne.NewStaticResource("resources/ui/light/app_settings.svg", uiLightAppSettings),
	UIIconAppSettingsSelected:      fyne.NewStaticResource("resources/ui/light/app_settings_selected.svg", uiLightAppSettingsSelected),
	UIIconConnected:                fyne.NewStaticResource("resources/ui/light/connected.svg", uiLightConnected),
	UIIconDisconnected:             fyne.NewStaticResource("resources/ui/light/disconnected.svg", uiLightDisconnected),
	UIIconConnecting:               fyne.NewStaticResource("resources/ui/light/connecting.svg", uiLightConnecting),
	UIIconNodeConnecting:           fyne.NewStaticResource("resources/ui/light/node_connecting.svg", uiLightNodeConnecting),
	UIIconNodeReconnecting:         fyne.NewStaticResource("resources/ui/light/node_reconnecting.svg", uiLightNodeReconnecting),
	UIIconMQTTProxyConnecting:      fyne.NewStaticResource("resources/ui/light/mqtt_proxy_connecting.svg", uiLightMQTTProxyConnecting),
	UIIconMQTTProxyConnected:       fyne.NewStaticResource("resources/ui/light/mqtt_proxy_connected.svg", uiLightMQTTProxyConnected),
	UIIconMQTTProxyLimited:         fyne.NewStaticResource("resources/ui/light/mqtt_proxy_limited.svg", uiLightMQTTProxyLimited),
	UIIconMQTTProxyRetrying:        fyne.NewStaticResource("resources/ui/light/mqtt_proxy_retrying.svg", uiLightMQTTProxyRetrying),
	UIIconMQTTProxyFailed:          fyne.NewStaticResource("resources/ui/light/mqtt_proxy_failed.svg", uiLightMQTTProxyFailed),
	UIIconNodeConnectedIdle:        fyne.NewStaticResource("resources/ui/light/node_connected_idle.svg", uiLightNodeConnectedIdle),
	UIIconNodeConnectedActive:      fyne.NewStaticResource("resources/ui/light/node_connected_active.svg", uiLightNodeConnectedActive),
	UIIconNodeSyncingIdle:          fyne.NewStaticResource("resources/ui/light/node_syncing_idle.svg", uiLightNodeSyncingIdle),
	UIIconNodeSyncingActive:        fyne.NewStaticResource("resources/ui/light/node_syncing_active.svg", uiLightNodeSyncingActive),
	UIIconMQTTProxyConnectedIdle:   fyne.NewStaticResource("resources/ui/light/mqtt_proxy_connected_idle.svg", uiLightMQTTProxyConnectedIdle),
	UIIconMQTTProxyConnectedActive: fyne.NewStaticResource("resources/ui/light/mqtt_proxy_connected_active.svg", uiLightMQTTProxyConnectedActive),
	UIIconPaused:                   fyne.NewStaticResource("resources/ui/light/paused.svg", uiLightPaused),
	UIIconNotConfigured: RecoloredIcon(
		fyne.NewStaticResource("resources/ui/light/disconnected.svg", uiLightDisconnected),
		color.NRGBA{R: 0x4c, G: 0x64, B: 0x7c, A: 0xff},
	),
	UIIconMapNodeMarker:   fyne.NewStaticResource("resources/ui/light/map_node_marker.svg", uiLightMapNodeMarker),
	UIIconUpdateAvailable: fyne.NewStaticResource("resources/ui/light/update_available.svg", uiLightUpdateAvailable),
	UIIconCloudUpload:     fyne.NewStaticResource("resources/ui/light/cloud_upload.svg", uiLightCloudUpload),
	UIIconCloudDownload:   fyne.NewStaticResource("resources/ui/light/cloud_download.svg", uiLightCloudDownload),
	UIIconLockGreen:       fyne.NewStaticResource("resources/ui/light/lock_green.svg", uiLightLockGreen),
	UIIconLockYellow:      fyne.NewStaticResource("resources/ui/light/lock_yellow.svg", uiLightLockYellow),
	UIIconLockRed:         fyne.NewStaticResource("resources/ui/light/lock_red.svg", uiLightLockRed),
	UIIconLockRedWarning:  fyne.NewStaticResource("resources/ui/light/lock_red_warning.svg", uiLightLockRedWarning),
	UIIconSpeakerMute:     fyne.NewStaticResource("resources/ui/light/speaker_mute.svg", uiLightSpeakerMute),
	UIIconBadgePrimary:    fyne.NewStaticResource("resources/ui/light/badge_primary.svg", uiLightBadgePrimary),
}

var strokeColor = regexp.MustCompile(`stroke="(#[0-9a-fA-F]+|currentColor)"`)

// RecoloredIcon paints a stroke-only icon in an opaque color. Fyne's themed and
// disabled resources only recolor fills, so they leave such an icon unchanged.
func RecoloredIcon(icon fyne.Resource, stroke color.Color) fyne.Resource {
	if icon == nil {
		return nil
	}
	rgb := color.NRGBAModel.Convert(stroke).(color.NRGBA)
	hex := fmt.Sprintf("%02x%02x%02x", rgb.R, rgb.G, rgb.B)

	// Fyne caches rendered images by name.
	return fyne.NewStaticResource(
		"recolored_"+hex+"_"+icon.Name(),
		strokeColor.ReplaceAll(icon.Content(), []byte(`stroke="#`+hex+`"`)),
	)
}

func UIIconResource(icon UIIcon, variant fyne.ThemeVariant) fyne.Resource {
	if variant == theme.VariantLight {
		if res, ok := uiLightIconResources[icon]; ok {
			return res
		}
	}
	if res, ok := uiDarkIconResources[icon]; ok {
		return res
	}

	return nil
}

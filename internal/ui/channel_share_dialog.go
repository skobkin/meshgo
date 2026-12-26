package ui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

const (
	removedChannelShareMessage  = "This channel was removed from the device, so it can't be shared."
	loadingChannelsShareMessage = "The channel list is still being loaded. Try again in a moment."
	changedChannelsShareMessage = "The device or its channels have changed while the settings were loading. Try again."
)

type channelShareOption struct {
	Index    int
	Title    string
	Settings meshapp.NodeChannelSettings
}

// handleChannelShareAction shares the channel of chat, whose key is the one it had
// at revision of the chat store.
func handleChannelShareAction(window fyne.Window, dep RuntimeDependencies, chat domain.Chat, revision uint64) {
	if window == nil {
		window = currentRuntimeWindow(dep)
	}
	if window == nil {
		return
	}
	if dep.Actions.NodeSettings == nil {
		showErrorModal(dep, fmt.Errorf("channel sharing is unavailable: node settings service is not configured"))

		return
	}
	if !isNodeSettingsConnected(dep) {
		showSharingInfo(dep, "Channel sharing is available only while connected to a device.")

		return
	}

	target, ok := localNodeSettingsTarget(dep)
	if !ok {
		showErrorModal(dep, fmt.Errorf("channel sharing is unavailable: local node ID is not known yet"))

		return
	}
	// The menu may have been opened before the node connected again.
	if !currentDownloadStatus(dep).ChannelsReady {
		showSharingInfo(dep, loadingChannelsShareMessage)

		return
	}
	var loadedRevision uint64
	if dep.Data.ChatStore != nil {
		loadedRevision = dep.Data.ChatStore.Revision()
		chat.Key, chat.Title = dep.Data.ChatStore.ResolveChatKey(chat.Key, revision)
	}
	if domain.IsRetiredKey(chat.Key) {
		showSharingInfo(dep, removedChannelShareMessage)

		return
	}

	loading := showBusyDialog(window, "Channel sharing", "Loading current channel and LoRa settings from the connected device…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), nodeSettingsOpTimeout*3)
		defer cancel()

		loadedChannels, err := dep.Actions.NodeSettings.LoadChannelSettings(ctx, target)
		if err != nil {
			fyne.Do(func() {
				if loading != nil {
					loading.Hide()
				}
				showErrorModal(dep, fmt.Errorf("load channel settings for sharing: %w", err))
			})

			return
		}

		loraSettings, err := dep.Actions.NodeSettings.LoadLoRaSettings(ctx, target)
		if err != nil {
			fyne.Do(func() {
				if loading != nil {
					loading.Hide()
				}
				showErrorModal(dep, fmt.Errorf("load LoRa settings for sharing: %w", err))
			})

			return
		}

		fyne.Do(func() {
			if loading != nil {
				loading.Hide()
			}
			now := chat.Key
			sameChannels := true
			if store := dep.Data.ChatStore; store != nil {
				now, _ = store.ResolveChatKey(chat.Key, loadedRevision)
				sameChannels = store.Revision() == loadedRevision
			}
			if domain.IsRetiredKey(now) {
				showSharingInfo(dep, removedChannelShareMessage)

				return
			}
			// The settings may be from before the change, so its new slot must
			// not be looked up in them.
			current, known := localNodeSettingsTarget(dep)
			preferred, found := sharedChannelIndex(dep.Data.ChatStore, loadedChannels, loraSettings, chat)
			if !sameChannels || !found || !known || current != target ||
				!isNodeSettingsConnected(dep) || !currentDownloadStatus(dep).ChannelsReady {
				showSharingInfo(dep, changedChannelsShareMessage)

				return
			}
			showChannelShareConfigDialog(window, dep, preferred, loadedChannels, loraSettings)
		})
	}()
}

func showChannelShareConfigDialog(
	window fyne.Window,
	dep RuntimeDependencies,
	preferred int,
	loaded meshapp.NodeChannelSettingsList,
	lora meshapp.NodeLoRaSettings,
) {
	if window == nil {
		return
	}

	presetTitle := nodeLoRaPrimaryChannelTitle(lora, "")
	options := buildChannelShareOptions(loaded.Channels, presetTitle)
	if len(options) == 0 {
		showSharingInfo(dep, "There are no channels available to share.")

		return
	}

	selected := initialChannelShareSelection(options, preferred)
	modeGroup := widget.NewRadioGroup([]string{"Replace", "Add"}, nil)
	modeGroup.Horizontal = true
	modeGroup.SetSelected("Replace")

	statusLabel := widget.NewLabel("")
	statusLabel.Wrapping = fyne.TextWrapWord

	channelList := container.NewVBox()
	for _, option := range options {
		option := option
		title := option.Title
		if title == "" {
			title = fmt.Sprintf("Channel %d", option.Index+1)
		}
		check := widget.NewCheck(fmt.Sprintf("%d. %s", option.Index+1, title), func(checked bool) {
			selected[option.Index] = checked
		})
		check.SetChecked(selected[option.Index])
		channelList.Add(check)
	}

	presetValue := strings.TrimSpace(presetTitle)
	if presetValue == "" {
		presetValue = "Custom"
	}
	modeHint := widget.NewLabel("Replace includes radio settings in the shared payload. Add keeps the receiver's current radio settings.")
	modeHint.Wrapping = fyne.TextWrapWord

	generateButton := widget.NewButton("Generate", nil)
	closeButton := widget.NewButton("Close", nil)

	content := container.NewBorder(
		nil,
		container.NewHBox(statusLabel, layout.NewSpacer(), closeButton, generateButton),
		nil,
		nil,
		container.NewVBox(
			widget.NewForm(
				widget.NewFormItem("Mode", modeGroup),
				widget.NewFormItem("LoRa preset", widget.NewLabel(presetValue)),
			),
			modeHint,
			widget.NewSeparator(),
			widget.NewLabel("Channels to share"),
			channelList,
		),
	)

	modal := dialog.NewCustomWithoutButtons("Share channels", content, window)
	closeButton.OnTapped = modal.Hide
	generateButton.OnTapped = func() {
		selectedChannels := make([]meshapp.NodeChannelSettings, 0, len(options))
		for _, option := range options {
			if selected[option.Index] {
				selectedChannels = append(selectedChannels, option.Settings)
			}
		}
		if len(selectedChannels) == 0 {
			statusLabel.SetText("Select at least one channel to share.")

			return
		}

		rawURL, err := meshapp.BuildChannelShareURL(selectedChannels, lora, modeGroup.Selected == "Add")
		if err != nil {
			statusLabel.SetText("Generate failed: " + err.Error())

			return
		}

		modal.Hide()
		showQRCodeShareModal(window, qrShareModalPayload{
			Title: "Share channels QR code",
			URL:   rawURL,
		})
	}

	modal.Resize(fyne.NewSize(520, 460))
	modal.Show()
}

// sharedChannelIndex finds the channel of chat in the list which the node gave.
// It is -1 for a chat which is no channel. It reports false if the node has
// another channel in the slot of the chat, or none.
func sharedChannelIndex(
	store *domain.ChatStore,
	loaded meshapp.NodeChannelSettingsList,
	lora meshapp.NodeLoRaSettings,
	chat domain.Chat,
) (int, bool) {
	slot := channelIndexFromChatKey(chat.Key)
	if slot < 0 {
		return -1, true
	}
	index := slices.IndexFunc(loaded.Slots, func(s meshapp.NodeChannelSlot) bool { return s.Index == slot })
	if index < 0 || len(loaded.Slots) != len(loaded.Channels) {
		return 0, false
	}

	configs := make([]domain.ChannelConfig, 0, len(loaded.Channels))
	for i, channel := range loaded.Channels {
		configs = append(configs, domain.ChannelConfig{
			Index: loaded.Slots[i].Index, Primary: loaded.Slots[i].Primary, Name: channel.Name, Key: channel.PSK,
		})
	}
	set := domain.NewChannelSet(configs, radio.ModemPresetTitle(lora.UsePreset, lora.ModemPreset))
	// Both lists are in the order of the slots.
	found := set.Slots[index]
	if store != nil {
		if token, synced := store.ChannelToken(slot); synced {
			return index, token == found.Token
		}
	}
	// Only the title is left to compare. A chat without its own has the key.
	title := strings.TrimSpace(chat.Title)

	return index, title == "" || title == chat.Key || title == found.Title
}

func buildChannelShareOptions(channels []meshapp.NodeChannelSettings, presetTitle string) []channelShareOption {
	options := make([]channelShareOption, 0, len(channels))
	for index, item := range channels {
		options = append(options, channelShareOption{
			Index:    index,
			Title:    nodeChannelDisplayTitle(item, index, presetTitle),
			Settings: cloneNodeChannelSettingsEntry(item),
		})
	}

	return options
}

func initialChannelShareSelection(options []channelShareOption, preferredIndex int) map[int]bool {
	selected := make(map[int]bool, len(options))
	if preferredIndex >= 0 {
		for _, option := range options {
			selected[option.Index] = option.Index == preferredIndex
		}

		return selected
	}

	for _, option := range options {
		selected[option.Index] = true
	}

	return selected
}

func channelIndexFromChatKey(chatKey string) int {
	chatKey = strings.TrimSpace(chatKey)
	if !strings.HasPrefix(chatKey, "channel:") {
		return -1
	}

	value, err := strconv.Atoi(strings.TrimPrefix(chatKey, "channel:"))
	if err != nil {
		return -1
	}

	return value
}

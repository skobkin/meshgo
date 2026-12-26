package app

// LoRaSlotAfter returns the frequency slot to keep when the form goes from
// before to after, like Android's LoRaSlotPolicy. Another region, preset or
// bandwidth has other slots, so the slot turns automatic. The slot of radio, the
// node's config, returns together with its values.
func LoRaSlotAfter(before, after, radio NodeLoRaSettings) uint32 {
	switch {
	case sameLoRaSlots(before, after):
		return after.ChannelNum
	case sameLoRaSlots(radio, after):
		return radio.ChannelNum
	default:
		return 0
	}
}

func sameLoRaSlots(a, b NodeLoRaSettings) bool {
	if a.Region != b.Region || a.UsePreset != b.UsePreset {
		return false
	}
	if a.UsePreset {
		return a.ModemPreset == b.ModemPreset
	}

	return a.Bandwidth == b.Bandwidth
}

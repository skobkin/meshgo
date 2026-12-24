package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// nodeSettingsValidator turns a parser used on Save into an entry validator,
// so that both apply the same rule. Assign it before the entry's form renders,
// otherwise the form creates no error text row for the field.
func nodeSettingsValidator[T any](parse func(string) (T, error)) fyne.StringValidator {
	return func(raw string) error {
		_, err := parse(raw)

		return err
	}
}

// nodeSettingsFieldValidator is nodeSettingsValidator for parsers that put the
// field name into their error messages.
func nodeSettingsFieldValidator[T any](fieldName string, parse func(string, string) (T, error)) fyne.StringValidator {
	return nodeSettingsValidator(func(raw string) (T, error) {
		return parse(fieldName, raw)
	})
}

// nodeSettingsValidatorWhen accepts any value while applies reports false,
// for fields that Save ignores in that state.
func nodeSettingsValidatorWhen(applies func() bool, validator fyne.StringValidator) fyne.StringValidator {
	return func(raw string) error {
		if !applies() {
			return nil
		}

		return validator(raw)
	}
}

// The required marker is a label suffix instead of FormItem.Required: Fyne 2.8
// takes the label alignment from its own marker segment, which left-aligns
// required labels. Switch back to FormItem.Required once Fyne fixes that.
const nodeSettingsRequiredMarker = " *"

func newNodeSettingsRequiredFormItem(label string, object fyne.CanvasObject) *widget.FormItem {
	return widget.NewFormItem(label+nodeSettingsRequiredMarker, object)
}

// setNodeSettingsFormItemsRequired shows or hides the required marker of
// conditionally required fields.
func setNodeSettingsFormItemsRequired(form *widget.Form, required bool, items ...*widget.FormItem) {
	changed := false
	for _, item := range items {
		text := strings.TrimSuffix(item.Text, nodeSettingsRequiredMarker)
		if required {
			text += nodeSettingsRequiredMarker
		}
		if item.Text != text {
			item.Text = text
			changed = true
		}
	}
	if changed {
		form.Refresh()
	}
}

// revalidateNodeSettingsEntries refreshes validation state after a change that
// the entries did not see, such as another widget switching their rule on or off.
func revalidateNodeSettingsEntries(entries ...*widget.Entry) {
	for _, entry := range entries {
		// The result is shown by the entry itself and checked again on Save.
		_ = entry.Validate()
	}
}

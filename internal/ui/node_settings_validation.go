package ui

import "fyne.io/fyne/v2"

// nodeSettingsValidator turns a parser used on Save into an entry validator,
// so that both apply the same rule. Assign it before the entry's form renders,
// otherwise the form creates no error text row for the field.
func nodeSettingsValidator[T any](parse func(string) (T, error)) fyne.StringValidator {
	return func(raw string) error {
		_, err := parse(raw)

		return err
	}
}

package main

import (
	"bytes"
	"reflect"
	"testing"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

func TestAppMetadata(t *testing.T) {
	got := appMetadata("1.2.3")
	icon := got.Icon
	if icon == nil || !bytes.Equal(icon.Content(), resources.LauncherIconSVG(config.DefaultApplicationIcon)) {
		t.Fatalf("expected the default launcher icon, got %v", icon)
	}
	if icon.Name() != "resources/ui/app_icons/"+string(config.DefaultApplicationIcon)+"/launcher.svg" {
		t.Fatalf("unexpected icon name %q", icon.Name())
	}
	got.Icon = nil
	want := fyne.AppMetadata{
		ID:         "meshgo",
		Name:       "meshgo",
		Version:    "1.2.3",
		Migrations: map[string]bool{"fyneDo": true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

func TestParseLaunchOptions(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    launchOptions
		wantErr bool
	}{
		{name: "defaults", args: nil, want: launchOptions{StartHidden: false}},
		{name: "start hidden", args: []string{"--start-hidden"}, want: launchOptions{StartHidden: true}},
		{name: "unexpected positional", args: []string{"extra"}, wantErr: true},
		{name: "unknown flag", args: []string{"--nope"}, wantErr: true},
	}

	for _, tc := range tests {
		got, err := parseLaunchOptions(tc.args)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}

			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: expected %+v, got %+v", tc.name, tc.want, got)
		}
	}
}

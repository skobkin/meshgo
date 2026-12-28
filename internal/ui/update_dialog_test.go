package ui

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	updates "github.com/skobkin/go4updates"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
)

func TestShowUpdateDialogNilWindow(t *testing.T) {
	showUpdateDialog(nil, updates.Result{}, fyneupdate.SelfUpdate{})
}

func TestShowUpdateDialog(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(1000, 800))

	const sha = "2c8a5547be2e8b8ac25de8881c8a6bf4e616f0f8"
	release := updates.Release{Version: "0.7.0", Body: "* " + sha + " feat: change", URL: "not a url"}
	showUpdateDialog(window, updates.Result{
		CurrentVersion: "0.6.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &release,
		Feed: updates.Feed{
			RepositoryURL: "https://git.example.com/owner/repo",
			Releases:      []updates.Release{release},
		},
	}, fyneupdate.SelfUpdate{})

	overlay := window.Canvas().Overlays().Top()
	if overlay == nil {
		t.Fatalf("expected update dialog overlay")
	}

	var openButton *widget.Button
	var commitLink *widget.HyperlinkSegment
	var width float32
	for _, object := range fynetest.LaidOutObjects(overlay) {
		switch current := object.(type) {
		case *widget.PopUp:
			width = current.Content.Size().Width
		case *widget.Button:
			if current.Text == "Open release" {
				openButton = current
			}
		case *widget.RichText:
			for _, segment := range current.Segments {
				if list, ok := segment.(*widget.ListSegment); ok {
					commitLink = findHyperlinkSegment(list.Segments())
				}
			}
		}
	}

	if width < 740 || width > updateDialogWidth {
		t.Fatalf("unexpected dialog width: %f", width)
	}
	if commitLink == nil {
		t.Fatalf("expected commit hash to be linked")
	}
	if commitLink.Text != sha[:10] {
		t.Fatalf("expected shortened commit hash, got %q", commitLink.Text)
	}
	if got, want := commitLink.URL.String(), "https://git.example.com/owner/repo/commit/"+sha; got != want {
		t.Fatalf("unexpected commit link: %q", got)
	}

	if openButton == nil {
		t.Fatalf("expected open release button")
	}
	fynetest.Tap(openButton)
	if window.Canvas().Overlays().Top() == overlay {
		t.Fatalf("expected error dialog after failing to open the release page")
	}
}

// Fyne loads images on the UI thread, in tables too, so a slow server would
// freeze the window.
func TestShowUpdateDialogDoesNotLoadTableImages(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(1000, 800))

	release := updates.Release{
		Version: "0.7.0",
		Body: "| ![](" + server.URL + "/header.png \"header shot\") |\n" +
			"|---|\n" +
			"| ![](" + server.URL + "/cell.png \"cell shot\") |\n",
	}
	showUpdateDialog(window, updates.Result{
		CurrentVersion: "0.6.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &release,
		Feed:           updates.Feed{Releases: []updates.Release{release}},
	}, fyneupdate.SelfUpdate{})

	overlay := window.Canvas().Overlays().Top()
	if overlay == nil {
		t.Fatalf("expected update dialog overlay")
	}

	var labels []string
	for _, object := range fynetest.LaidOutObjects(overlay) {
		if label, ok := object.(*widget.Label); ok {
			labels = append(labels, label.Text)
		}
	}

	for _, want := range []string{"header shot", "cell shot"} {
		if !slices.Contains(labels, want) {
			t.Errorf("no placeholder for the image %q in %q", want, labels)
		}
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("release notes sent %d image requests, want none", got)
	}
}

func findHyperlinkSegment(segments []widget.RichTextSegment) *widget.HyperlinkSegment {
	for _, segment := range segments {
		switch current := segment.(type) {
		case *widget.HyperlinkSegment:
			return current
		case widget.RichTextBlock:
			if found := findHyperlinkSegment(current.Segments()); found != nil {
				return found
			}
		}
	}

	return nil
}

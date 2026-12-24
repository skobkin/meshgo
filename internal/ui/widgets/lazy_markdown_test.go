package widgets

import (
	"reflect"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func testImageSegment(name string) *widget.ImageSegment {
	return &widget.ImageSegment{Source: storage.NewFileURI("/nonexistent/" + name)}
}

func imageSegmentFixtures() map[string]struct {
	segments []widget.RichTextSegment
	images   int
} {
	text := &widget.TextSegment{Text: "text"}

	return map[string]struct {
		segments []widget.RichTextSegment
		images   int
	}{
		"top level": {
			segments: []widget.RichTextSegment{text, testImageSegment("a.png")},
			images:   1,
		},
		"list": {
			segments: []widget.RichTextSegment{&widget.ListSegment{Items: []widget.RichTextSegment{
				&widget.ParagraphSegment{Texts: []widget.RichTextSegment{testImageSegment("a.png")}},
				testImageSegment("b.png"),
			}}},
			images: 2,
		},
		"paragraph": {
			segments: []widget.RichTextSegment{&widget.ParagraphSegment{Texts: []widget.RichTextSegment{
				text, testImageSegment("a.png"),
			}}},
			images: 1,
		},
		"table header cell": {
			segments: []widget.RichTextSegment{&widget.TableSegment{
				Headers: [][]widget.RichTextSegment{{testImageSegment("a.png")}},
				Rows:    [][][]widget.RichTextSegment{{{text}}},
			}},
			images: 1,
		},
		"table body cell": {
			segments: []widget.RichTextSegment{&widget.TableSegment{
				Headers: [][]widget.RichTextSegment{{text}},
				Rows:    [][][]widget.RichTextSegment{{{text}}, {{text, testImageSegment("a.png")}}},
			}},
			images: 1,
		},
		"table inside list": {
			segments: []widget.RichTextSegment{&widget.ListSegment{Items: []widget.RichTextSegment{
				&widget.TableSegment{Rows: [][][]widget.RichTextSegment{{{testImageSegment("a.png")}}}},
			}}},
			images: 1,
		},
	}
}

func countLazyImageSegments(segments []widget.RichTextSegment) int {
	count := 0
	for _, segment := range segments {
		switch current := segment.(type) {
		case *LazyMarkdownImageSegment:
			count++
		case *widget.ListSegment:
			count += countLazyImageSegments(current.Items)
		case *widget.ParagraphSegment:
			count += countLazyImageSegments(current.Texts)
		case *widget.TableSegment:
			for _, cell := range current.Headers {
				count += countLazyImageSegments(cell)
			}
			for _, row := range current.Rows {
				for _, cell := range row {
					count += countLazyImageSegments(cell)
				}
			}
		}
	}

	return count
}

func TestCountMarkdownImageSegments(t *testing.T) {
	for name, fixture := range imageSegmentFixtures() {
		t.Run(name, func(t *testing.T) {
			if got := CountMarkdownImageSegments(fixture.segments); got != fixture.images {
				t.Fatalf("expected %d image segments, got %d", fixture.images, got)
			}
		})
	}
}

func TestRewriteMarkdownImageSegments(t *testing.T) {
	for name, fixture := range imageSegmentFixtures() {
		t.Run(name, func(t *testing.T) {
			rewritten := RewriteMarkdownImageSegments(fixture.segments, nil)

			if got := CountMarkdownImageSegments(rewritten); got != 0 {
				t.Fatalf("expected no image segments after rewrite, got %d", got)
			}
			if got := countLazyImageSegments(rewritten); got != fixture.images {
				t.Fatalf("expected %d lazy segments, got %d", fixture.images, got)
			}
			if got := CountMarkdownImageSegments(fixture.segments); got != fixture.images {
				t.Fatalf("input was mutated: expected %d image segments, got %d", fixture.images, got)
			}
		})
	}
}

func TestRewriteMarkdownImageSegments_PreservesTableShape(t *testing.T) {
	alignments := []fyne.TextAlign{fyne.TextAlignCenter, fyne.TextAlignTrailing}
	table := &widget.TableSegment{
		Rows:       [][][]widget.RichTextSegment{{{testImageSegment("a.png")}, {}}},
		Alignments: alignments,
	}

	rewritten := RewriteMarkdownImageSegments([]widget.RichTextSegment{table}, nil)
	got, ok := rewritten[0].(*widget.TableSegment)
	if !ok {
		t.Fatalf("expected *widget.TableSegment, got %T", rewritten[0])
	}
	if got.Headers != nil {
		t.Fatalf("expected header-less table to stay header-less, got %v", got.Headers)
	}
	if len(got.Rows) != 1 || len(got.Rows[0]) != 2 {
		t.Fatalf("unexpected row shape: %v", got.Rows)
	}
	if !reflect.DeepEqual(got.Alignments, alignments) {
		t.Fatalf("expected alignments %v, got %v", alignments, got.Alignments)
	}
}

func TestNewLazyMarkdownRichText_RewritesTableImages(t *testing.T) {
	app := fynetest.NewApp()
	defer app.Quit()

	markdown := "| ![head](file:///nonexistent/head.png) | Name |\n" +
		"| --- | --- |\n" +
		"| ![body](file:///nonexistent/body.png) | value |\n"

	parsed := widget.NewRichTextFromMarkdown(markdown)
	if got := CountMarkdownImageSegments(parsed.Segments); got != 2 {
		t.Fatalf("expected parser to yield 2 table images, got %d", got)
	}

	text := NewLazyMarkdownRichText(markdown)
	if got := CountMarkdownImageSegments(text.Segments); got != 0 {
		t.Fatalf("expected no image segments, got %d", got)
	}
	if got := countLazyImageSegments(text.Segments); got != 2 {
		t.Fatalf("expected 2 lazy segments, got %d", got)
	}
}

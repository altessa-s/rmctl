// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package debug

import (
	"errors"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/cmd/rmctl/commands/clitest"
	"github.com/altessa-s/rmctl/cmd/rmctl/commands/cliutil"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
)

// pagesFixture returns a notebook document with two pages holding a heading, a highlight and stroke
// statistics.
func pagesFixture() port.DocumentText {
	return port.DocumentText{
		Item: clitest.Item(clitest.Spec{ID: "d-notes", Name: "Notes", Kind: domain.KindNotebook}),
		Pages: []domain.Page{
			{
				ID: "p-1", Number: 1,
				Paragraphs: []domain.Paragraph{{Text: "Secret plan", Style: domain.StyleHeading}},
				Highlights: []domain.Highlight{{ID: "1:9", Text: "marked words", HasText: true, Color: "yellow", Rects: []domain.Rect{{}, {}}}},
				Stats: domain.PageStats{
					Strokes: 5, StrokesByTool: map[string]int{"fineliner": 3, "pencil": 2}, StrokesByColor: map[string]int{"black": 4, "red": 1},
					AnchoredStrokes: 1, Images: 2, SkippedBlocks: 1, PaperWidth: 1404, PaperHeight: 1872,
				},
			},
			{ID: "p-2", Number: 2},
		},
	}
}

// TestPage pins that debug page masks the user's text without --raw, shows it with --raw, and
// matches the golden files for the plain and table forms.
func TestPage(t *testing.T) {
	t.Parallel()

	r := run(t, &clitest.Fake{Document: pagesFixture()}, "page", "/Notes", "--page", "1,2")
	if r.Code != cliutil.CodeOK {
		t.Fatalf("%d %v", r.Code, r.Error)
	}

	clitest.Golden(t, "page", r.Out)
	tbl := clitest.Exec(t, (&clitest.Fake{Document: pagesFixture()}).Services(), clitest.Options{OutTerminal: true}, build,
		"debug", "page", "/Notes", "--raw", "--color", "never")
	clitest.Golden(t, "page-table", tbl.Out)

	if strings.Contains(r.Out, "Secret") || strings.Contains(r.Out, "marked words") {
		t.Fatalf("the user's text without --raw:\n%s", r.Out)
	}

	raw := run(t, &clitest.Fake{Document: pagesFixture()}, "page", "/Notes", "--raw")
	if !strings.Contains(raw.Out, "\n2\tSecret plan\n") || !strings.Contains(raw.Out, "\n1:9\tyellow\tmarked words\n") {
		t.Fatalf("%s", raw.Out)
	}
}

// TestPageJSON pins that debug page --json masks the text, and that --raw includes the paragraph
// and highlight text.
func TestPageJSON(t *testing.T) {
	t.Parallel()
	r := run(t, &clitest.Fake{Document: pagesFixture()}, "page", "d-notes", "--json")
	clitest.Golden(t, "page-json", r.Out)

	if strings.Contains(r.Out, "Secret") {
		t.Fatal("the user's text without --raw")
	}

	raw := run(t, &clitest.Fake{Document: pagesFixture()}, "page", "d-notes", "--json", "--raw")
	if !strings.Contains(raw.Out, `"text": "Secret plan"`) || !strings.Contains(raw.Out, `"text": "marked words"`) {
		t.Fatalf("%s", raw.Out)
	}
}

// TestPageErrors pins that a document without pages is the no-pages error, that a missing argument
// is a usage error, and that missing services are reported.
func TestPageErrors(t *testing.T) {
	t.Parallel()

	r := run(t, &clitest.Fake{PagesErr: domain.ErrPagesUnsupported}, "page", "d-x")
	if r.Code != cliutil.CodeError || !errors.Is(r.Error, cliutil.ErrNoPages) || !strings.HasPrefix(r.Error.Error(), "debug page: ") {
		t.Fatalf("%d %v", r.Code, r.Error)
	}

	if r = run(t, &clitest.Fake{}, "page"); r.Code != cliutil.CodeUsage {
		t.Fatalf("%d", r.Code)
	}

	if r = clitest.Exec(t, cliutil.Services{}, clitest.Options{}, build, "debug", "page", "x"); !errors.Is(r.Error, cliutil.ErrNoService) {
		t.Fatal(r.Error)
	}
}

// TestCounts pins that counts lists entries by descending count with ties by name, and that empty
// counts and paper size print nothing.
func TestCounts(t *testing.T) {
	t.Parallel()

	if got := counts(map[string]int{"b": 1, "a": 1, "c": 3}); got != "c 3,a 1,b 1" {
		t.Fatal(got)
	}

	if counts(nil) != "" || paper(domain.PageStats{PaperWidth: 1}) != "" {
		t.Fatal("empty")
	}
}

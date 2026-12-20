//go:build (darwin || linux || windows) && cgo && !norender

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package renderer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"

	rmrender "github.com/altessa-s/rmrender-go"
)

// notes is a three-page notebook: plain text, styled text and a highlight.
func notes(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile("testdata/Notes.rmdoc")
	if err != nil {
		t.Fatal(err)
	}

	return data
}

// testRenderer returns a renderer that is closed when the test ends.
func testRenderer(t *testing.T) *Renderer {
	t.Helper()

	r := New()

	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})

	return r
}

// TestCloseBeforeFirstRender pins that closing a renderer that never drew succeeds and that its
// fonts are unavailable afterwards with os.ErrClosed.
func TestCloseBeforeFirstRender(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	if f, err := r.fonts(); f != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("fonts after closing unused renderer: %v, %v", f, err)
	}
}

// TestCloseReleasesLoadedFonts pins that after the renderer is closed, drawing with the font set it
// had loaded fails with ErrInvalidArgument.
func TestCloseReleasesLoadedFonts(t *testing.T) {
	t.Parallel()
	r := testRenderer(t)

	fontSet, err := r.fonts()
	if err != nil {
		t.Fatal(err)
	}

	doc, err := rmrender.OpenDocument(notes(t), nil)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = doc.Close() }()

	if err = r.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err = doc.PageSVG(t.Context(), 0, &rmrender.Options{Fonts: fontSet}); !errors.Is(err, rmrender.ErrInvalidArgument) {
		t.Fatalf("drawing with the released font set: %v", err)
	}
}

// TestRenderPDF pins that every PDF mode on every paper size produces a PDF of three pages with no
// skipped blocks.
func TestRenderPDF(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	if err := r.Available(); err != nil {
		t.Fatal(err)
	}

	for _, m := range []port.PDFMode{port.PDFFresh, port.PDFPreserving, port.PDFRecomposed} {
		for _, p := range []port.Paper{port.PaperA4, port.PaperLetter, port.PaperTablet} {
			out, report, err := draw(t.Context(), r, notes(t), "", port.RenderOptions{Mode: m, Paper: p})
			if err != nil || !bytes.HasPrefix(out, []byte("%PDF-")) || report.Pages != 3 || report.SkippedBlocks != 0 || report.MissingPages != 0 {
				t.Fatalf("%s %s: %+v %v", m, p, report, err)
			}
		}
	}
}

// Either grain draws the whole document; how differently is the backend's.
func TestRenderPDFGrain(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	for _, g := range []port.PDFGrain{port.PDFGrainMask, port.PDFGrainGroup} {
		out, report, err := draw(t.Context(), r, notes(t), "", port.RenderOptions{Grain: g, Paper: port.PaperA4})
		if err != nil || !bytes.HasPrefix(out, []byte("%PDF-")) || report.Pages != 3 {
			t.Fatalf("%s: %+v %v", g, report, err)
		}
	}
}

// TestRenderPNG pins that page 2 renders as one PNG whose width is 1404 pixels at scale 1 and 702
// at scale 0.5.
func TestRenderPNG(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	for _, c := range []struct {
		scale float64
		width int
	}{{1, 1404}, {0.5, 702}} {
		out, report, err := draw(t.Context(), r, notes(t), "a1b2", port.RenderOptions{Page: 2, Scale: c.scale, Paper: port.PaperA4})
		if err != nil || report.Pages != 1 || report.MissingPages != 0 {
			t.Fatalf("%+v %v", report, err)
		}

		config, err := png.DecodeConfig(bytes.NewReader(out))
		if err != nil || config.Width != c.width {
			t.Fatalf("scale %g: %+v %v", c.scale, config, err)
		}
	}
}

// TestRenderJPEG pins that page 2 renders as one JPEG that decodes, with the width following the
// scale and with the default and an explicit quality.
func TestRenderJPEG(t *testing.T) {
	t.Parallel()
	r := testRenderer(t)

	for _, c := range []struct {
		scale   float64
		quality int
		width   int
	}{{1, 0, 1404}, {0.5, 90, 702}} {
		opts := port.RenderOptions{Page: 2, Format: port.FormatJPEG, Scale: c.scale, Quality: c.quality, Paper: port.PaperA4}

		out, report, err := draw(t.Context(), r, notes(t), "", opts)
		if err != nil || report.Pages != 1 {
			t.Fatalf("%+v %v", report, err)
		}

		img, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil || img.Bounds().Dx() != c.width {
			t.Fatalf("scale %g: %v", c.scale, err)
		}
	}
}

// TestRenderSVG pins that page 3 renders as one page of well-formed XML whose root element is svg.
func TestRenderSVG(t *testing.T) {
	t.Parallel()

	out, report, err := draw(t.Context(), testRenderer(t), notes(t), "", port.RenderOptions{Page: 3, Format: port.FormatSVG, Paper: port.PaperA4})
	if err != nil || report.Pages != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	// The page is one well-formed document whose root is <svg>.
	d := xml.NewDecoder(bytes.NewReader(out))

	var root string

	for {
		tok, terr := d.Token()
		if errors.Is(terr, io.EOF) {
			break
		}

		if terr != nil {
			t.Fatalf("%v: %.200s", terr, out)
		}

		if start, ok := tok.(xml.StartElement); ok && root == "" {
			root = start.Name.Local
		}
	}

	if root != "svg" {
		t.Fatalf("root %q", root)
	}
}

// Every page of the notebook has a lined template, which --no-template
// leaves out of each format.
func TestRenderNoTemplates(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	for _, opts := range []port.RenderOptions{
		{Paper: port.PaperA4},
		{Page: 1, Format: port.FormatPNG, Scale: 0.5, Paper: port.PaperA4},
		{Page: 1, Format: port.FormatJPEG, Scale: 0.5, Paper: port.PaperA4},
		{Page: 1, Format: port.FormatSVG, Paper: port.PaperA4},
	} {
		with, _, err := draw(t.Context(), r, notes(t), "", opts)
		if err != nil {
			t.Fatalf("%+v: %v", opts, err)
		}

		opts.NoTemplates = true

		without, _, err := draw(t.Context(), r, notes(t), "", opts)
		if err != nil {
			t.Fatalf("%+v: %v", opts, err)
		}

		if bytes.Equal(with, without) {
			t.Fatalf("%+v: the same bytes without the template", opts)
		}
		// The template's lines are marks on the page, so the page without
		// it carries less: less ink, fewer SVG paths. A PDF only
		// has to differ; its size depends on the backend's compression.
		var a, b int

		switch opts.Format {
		case port.FormatPNG, port.FormatJPEG:
			a, b = inked(t, with), inked(t, without)
		case port.FormatSVG:
			a, b = bytes.Count(with, []byte("<path")), bytes.Count(without, []byte("<path"))
		default:
			continue
		}

		if b >= a {
			t.Fatalf("%+v: %d ink with the template, %d without", opts, a, b)
		}
	}
}

// TestRenderFails pins that a page past the end gives ErrNoSuchPage, a non-archive gives
// ErrInvalidArgument, and a canceled context stops every output kind with its cause.
func TestRenderFails(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	if _, _, err := draw(t.Context(), r, notes(t), "", port.RenderOptions{Page: 4, Scale: 1}); !errors.Is(err, domain.ErrNoSuchPage) {
		t.Fatalf("page 4 of 3: %v", err)
	}

	if _, _, err := draw(t.Context(), r, []byte("not an archive"), "", port.RenderOptions{}); !errors.Is(err, rmrender.ErrInvalidArgument) {
		t.Fatalf("not an archive: %v", err)
	}
	// A canceled context stops the drawing and says why.
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stop")
	cancel(cause)

	for _, opts := range []port.RenderOptions{
		{}, {Page: 1, Scale: 1}, {Page: 1, Format: port.FormatJPEG, Scale: 1}, {Page: 1, Format: port.FormatSVG},
	} {
		if _, _, err := draw(ctx, r, notes(t), "", opts); !errors.Is(err, cause) {
			t.Fatalf("%+v: %v", opts, err)
		}
	}
}

// draw is r.Render into memory.
func draw(ctx context.Context, r *Renderer, archive []byte, id domain.ItemID, opts port.RenderOptions) ([]byte, port.RenderReport, error) {
	var b bytes.Buffer

	report, err := r.Render(ctx, archive, id, opts, &b)

	return b.Bytes(), report, err
}

// writes counts what it is written, failing every write with fail once
// failAt writes (from 1) have been made.
type writes struct {
	bytes.Buffer
	count, failAt int
	fail          error
}

// Write counts the call and fails with fail once failAt writes have been made, otherwise appends to
// the buffer.
func (w *writes) Write(p []byte) (int, error) {
	w.count++
	if w.failAt != 0 && w.count >= w.failAt {
		return 0, w.fail
	}

	return w.Buffer.Write(p)
}

// A PDF goes to the writer as it is drawn, up to MaxPDFBytes rather than
// rmrender-go's in-memory default, and the writer's failure is the
// drawing's.
func TestRenderPDFWrites(t *testing.T) {
	t.Parallel()

	if MaxPDFBytes <= rmrender.DefaultLimits().MaximumPDFBytes {
		t.Fatalf("MaxPDFBytes %d", MaxPDFBytes)
	}

	r := testRenderer(t)

	var w writes

	report, err := r.Render(t.Context(), notes(t), "", port.RenderOptions{Paper: port.PaperA4}, &w)
	if err != nil || report.Pages != 3 || w.count == 0 || !bytes.HasPrefix(w.Bytes(), []byte("%PDF-")) ||
		!bytes.HasSuffix(w.Bytes(), []byte("%%EOF\n")) {
		t.Fatalf("%+v %v: %d writes", report, err, w.count)
	}

	full := errors.New("disk full")
	for _, opts := range []port.RenderOptions{{Paper: port.PaperA4}, {Page: 1, Scale: 0.25, Paper: port.PaperA4}} {
		failing := writes{failAt: 1, fail: full}
		if _, err := r.Render(t.Context(), notes(t), "", opts, &failing); !errors.Is(err, full) {
			t.Fatalf("%+v: %v", opts, err)
		}
	}
}

// TestOptionMapping pins that every port paper, PDF mode, grain and unreadable-page option maps to
// its rmrender value, with the empty unreadable option mapping to the default.
func TestOptionMapping(t *testing.T) {
	t.Parallel()

	if paper(port.PaperLetter) != rmrender.PaperLetter || paper(port.PaperTablet) != rmrender.PaperTablet || paper("") != rmrender.PaperA4 {
		t.Fatal("paper")
	}

	if mode(port.PDFPreserving) != rmrender.PDFPreserving || mode(port.PDFRecomposed) != rmrender.PDFRecomposed || mode("") != rmrender.PDFFresh {
		t.Fatal("mode")
	}

	if grain(port.PDFGrainGroup) != rmrender.PDFGrainGroup || grain(port.PDFGrainMask) != rmrender.PDFGrainMask || grain("") != rmrender.PDFGrainMask {
		t.Fatal("grain")
	}

	if unreadable(port.UnreadableBlank) != rmrender.UnreadableBlank || unreadable(port.UnreadableStrict) != rmrender.UnreadableStrict ||
		unreadable(port.UnreadablePlaceholder) != rmrender.UnreadablePlaceholder || unreadable("") != rmrender.UnreadablePlaceholder {
		t.Fatal("unreadable")
	}
}

// withSecondPage replaces page 2's file, or omits it when name is empty.
func withSecondPage(t *testing.T, name string, page []byte) []byte {
	t.Helper()
	data := notes(t)

	in, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}

	var b bytes.Buffer

	out := zip.NewWriter(&b)

	for _, f := range in.File {
		if f.Name != "a1b2/p2.rm" {
			if err := out.Copy(f); err != nil {
				t.Fatal(err)
			}

			continue
		}

		if name == "" {
			continue
		}

		w, err := out.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err = w.Write(page); err != nil {
			t.Fatal(err)
		}
	}

	if err = out.Close(); err != nil {
		t.Fatal(err)
	}

	return b.Bytes()
}

// TestRenderMissingPage pins that a page whose archive entry is absent, under any entry name form,
// counts as missing and not unreadable, in whole-document and single-page requests.
func TestRenderMissingPage(t *testing.T) {
	t.Parallel()

	r := testRenderer(t)
	for _, name := range []string{"", "other/p2.rm", "p2.rm"} {
		archive := withSecondPage(t, name, []byte("unused"))

		for _, tc := range []struct{ page, pages, missing int }{{0, 3, 1}, {2, 1, 1}, {1, 1, 0}} {
			opts := port.RenderOptions{Page: tc.page, Format: port.FormatSVG, Unreadable: port.UnreadableStrict}

			_, report, err := draw(t.Context(), r, archive, "a1b2", opts)
			if err != nil || report.Pages != tc.pages || report.MissingPages != tc.missing || report.UnreadablePages != 0 {
				t.Fatalf("entry %q, page %d: %+v, %v", name, tc.page, report, err)
			}
		}
	}
}

// Device-layout archives allow at most two path components. The renderer
// rejects a nested entry before it can report any page counts.
func TestRenderRejectsNestedPage(t *testing.T) {
	t.Parallel()
	archive := withSecondPage(t, "a1b2/sub/p2.rm", []byte("unused"))

	_, _, err := draw(t.Context(), testRenderer(t), archive, "a1b2", port.RenderOptions{})
	if !errors.Is(err, rmrender.ErrInvalidArgument) {
		t.Fatalf("nested page: %v", err)
	}
}

// A page that does not parse is drawn as the option says, and counted, in
// the whole document and drawn alone; strict fails naming it, from 1.
func TestRenderUnreadable(t *testing.T) {
	t.Parallel()
	r := testRenderer(t)

	archive := withSecondPage(t, "a1b2/p2.rm", []byte("not a page"))
	for _, u := range []port.Unreadable{"", port.UnreadablePlaceholder, port.UnreadableBlank} {
		out, report, err := draw(t.Context(), r, archive, "", port.RenderOptions{Unreadable: u})
		if err != nil || !bytes.HasPrefix(out, []byte("%PDF-")) || report.Pages != 3 || report.UnreadablePages != 1 {
			t.Fatalf("%q: %+v %v", u, report, err)
		}

		for page, want := range map[int]int{1: 0, 2: 1} {
			for _, format := range []port.Format{port.FormatPNG, port.FormatSVG} {
				opts := port.RenderOptions{Page: page, Format: format, Scale: 0.25, Unreadable: u}
				if _, report, err = draw(t.Context(), r, archive, "", opts); err != nil || report.Pages != 1 || report.UnreadablePages != want {
					t.Fatalf("%+v: %+v %v", opts, report, err)
				}
			}
		}
	}

	strict := port.RenderOptions{Unreadable: port.UnreadableStrict}

	_, _, err := draw(t.Context(), r, archive, "", strict)
	if !errors.Is(err, domain.ErrUnreadablePage) || err.Error() != "draw the PDF: page 2 (p2) does not parse; "+domain.ErrUnreadablePage.Error() {
		t.Fatalf("strict: %v", err)
	}

	strict.Page, strict.Scale = 2, 0.25
	if _, _, err = draw(t.Context(), r, archive, "", strict); !errors.Is(err, domain.ErrUnreadablePage) {
		t.Fatalf("strict page: %v", err)
	}

	strict.Page = 1
	if _, report, err := draw(t.Context(), r, archive, "", strict); err != nil || report.UnreadablePages != 0 {
		t.Fatalf("strict readable page: %+v %v", report, err)
	}
	// A page of a newer version than this build reads says so.
	newer := withSecondPage(t, "a1b2/p2.rm", []byte("reMarkable .lines file, version=9          "))

	_, _, err = draw(t.Context(), r, newer, "", port.RenderOptions{Unreadable: port.UnreadableStrict})
	if !errors.Is(err, domain.ErrUnreadablePage) || !strings.Contains(err.Error(), "page 2 (p2) is of a format this rmctl does not read") {
		t.Fatalf("newer: %v", err)
	}
	// A document without such a page draws the same whatever the option.
	var drawn [][]byte

	for _, u := range []port.Unreadable{port.UnreadablePlaceholder, port.UnreadableBlank, port.UnreadableStrict} {
		out, report, err := draw(t.Context(), r, notes(t), "", port.RenderOptions{Page: 2, Scale: 0.25, Unreadable: u})
		if err != nil || report.UnreadablePages != 0 {
			t.Fatalf("%s: %+v %v", u, report, err)
		}

		drawn = append(drawn, out)
	}

	if !bytes.Equal(drawn[0], drawn[1]) || !bytes.Equal(drawn[0], drawn[2]) {
		t.Fatal("the option changed a readable page")
	}
}

// inked is how much darker than white a PNG or JPEG page is, summed over
// its pixels: faint template lines count as much as their shade.
func inked(t *testing.T, data []byte) int {
	t.Helper()

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	n := 0

	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			n += int(3*0xffff-r-g-bl) >> 8
		}
	}

	return n
}

// TestPageProgressUsesDocumentCounts pins that PDF, SVG, PNG and JPEG renders report progress from
// 0 to the three document pages and the report counts three pages.
func TestPageProgressUsesDocumentCounts(t *testing.T) {
	t.Parallel()

	for _, opts := range []port.RenderOptions{
		{Mode: port.PDFFresh}, {Mode: port.PDFPreserving}, {Mode: port.PDFRecomposed},
		{Page: 1, Format: port.FormatSVG}, {Page: 1, Format: port.FormatPNG, Scale: 0.25},
		{Page: 1, Format: port.FormatJPEG, Scale: 0.25},
	} {
		var steps [][2]int64

		opts.Progress = func(n, total int64) { steps = append(steps, [2]int64{n, total}) }

		_, report, err := draw(t.Context(), testRenderer(t), notes(t), "", opts)
		if err != nil {
			t.Fatal(err)
		}

		want := [][2]int64{{0, 3}, {1, 3}, {2, 3}, {3, 3}}
		if opts.Page > 0 {
			want = [][2]int64{{0, 1}, {1, 1}}
		}

		if !slices.Equal(steps, want) || report.Pages != int(want[len(want)-1][1]) {
			t.Fatalf("mode %s page %d: pages %+v, progress %v; want %v", opts.Mode, opts.Page, report, steps, want)
		}
	}
}

// TestPageProgressCancellation pins that canceling after the first reported page ends each PDF mode
// with the cancel cause and no progress report out of order.
func TestPageProgressCancellation(t *testing.T) {
	t.Parallel()

	for _, mode := range []port.PDFMode{port.PDFFresh, port.PDFPreserving, port.PDFRecomposed} {
		ctx, cancel := context.WithCancelCause(t.Context())
		cause := errors.New("stop after first settled page")

		var steps [][2]int64

		opts := port.RenderOptions{Mode: mode, Progress: func(n, total int64) {
			steps = append(steps, [2]int64{n, total})
			if n == 1 {
				cancel(cause)
			}
		}}
		_, _, err := draw(ctx, testRenderer(t), notes(t), "", opts)

		cancel(nil)
		// Reports lag drawing, so pages that settled before the cancellation
		// can still be reported after it, and a cancellation arriving after
		// the last page may let the export finish.
		full := [][2]int64{{0, 3}, {1, 3}, {2, 3}, {3, 3}}
		if err == nil {
			if !slices.Equal(steps, full) {
				t.Fatalf("mode %s: finished with progress %v; want %v", mode, steps, full)
			}

			continue
		}

		if !errors.Is(err, cause) {
			t.Fatalf("mode %s: error %v; want %v", mode, err, cause)
		}

		if len(steps) < 2 || len(steps) > 4 || !slices.Equal(steps, full[:len(steps)]) {
			t.Fatalf("mode %s: progress after cancellation %v; want an ordered prefix of %v from %v", mode, steps, full[:4], full[:2])
		}
	}
}

// TestPageProgressCompletesWhenOutputOmitsPages pins that when a page limit makes the export hold
// fewer pages than the document, progress still reaches the final step.
func TestPageProgressCompletesWhenOutputOmitsPages(t *testing.T) {
	t.Parallel()
	r := testRenderer(t)

	f, err := r.fonts()
	if err != nil {
		t.Fatal(err)
	}

	doc, err := rmrender.OpenDocument(notes(t), nil)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = doc.Close() }()

	var steps [][2]int64

	opts := port.RenderOptions{Progress: func(n, total int64) { steps = append(steps, [2]int64{n, total}) }}
	// The native page limit deterministically exercises a successful export
	// with fewer output pages than the document announced at the start.
	report, err := writePDF(t.Context(), doc, opts, &rmrender.Options{Fonts: f, MaximumPages: 2}, io.Discard)
	if err != nil || report.Pages != 2 || doc.Len() != 3 {
		t.Fatalf("limited export: %+v, document pages %d, error %v", report, doc.Len(), err)
	}

	want := [][2]int64{{0, 3}, {1, 3}, {2, 3}, {3, 3}}
	if !slices.Equal(steps, want) {
		t.Fatalf("progress %v; want %v", steps, want)
	}
}

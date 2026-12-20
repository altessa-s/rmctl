// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/altessa-s/rmctl/internal/domain"
)

// TestDerivedFileName pins that DerivedFileName swaps the extension of a document name for the
// given one, adds it to a name without one, and replaces the characters that cannot be in a file
// name.
func TestDerivedFileName(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"Paper.pdf": "Paper.md", "Book.EPUB": "Book.md", "Notes": "Notes.md", ".pdf": ".pdf.md", "a/b: c": "a-b- c.md", "..": "unnamed.md",
	} {
		if got := domain.DerivedFileName(name, "md"); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// TestPageLink pins that a page link template parses and prints back unchanged, that Target builds
// the relative, URL-escaped link to a page for names at several folder depths, that bad templates
// fail with ErrBadPageLink, and that an empty template is the zero link.
func TestPageLink(t *testing.T) {
	t.Parallel()

	l, err := domain.ParsePageLink("{root}../pdf/{path}.pdf#page={page}&id={id}&name={name}")
	if err != nil || l.IsZero() || l.String() != "{root}../pdf/{path}.pdf#page={page}&id={id}&name={name}" {
		t.Fatalf("%v %v", l, err)
	}

	for rel, want := range map[string]string{
		"Paper":           "../pdf/Paper.pdf#page=3&id=d1&name=Paper",
		"Sub/Deep/<a>":    "../../../pdf/Sub/Deep/%3Ca%3E.pdf#page=3&id=d1&name=%3Ca%3E",
		"Sub/Paper (d1x)": "../../pdf/Sub/Paper (d1x).pdf#page=3&id=d1&name=Paper (d1x)",
	} {
		if got := l.Target(rel, "d1", 3); got != want {
			t.Errorf("%q: %q, want %q", rel, got, want)
		}
	}

	for _, bad := range []string{"{file}.pdf", "{path}.pdf#page={page", "{{page}}x{"} {
		if _, err := domain.ParsePageLink(bad); !errors.Is(err, domain.ErrBadPageLink) {
			t.Errorf("%q: %v", bad, err)
		}
	}

	if zero, err := domain.ParsePageLink(""); err != nil || !zero.IsZero() {
		t.Fatal(zero, err)
	}
}

// TestNoteTagsAndType pins that NoteTags trims, drops a leading hash, joins words with dashes,
// removes empties and duplicates and sorts, and that NoteType names the note type of each document
// kind.
func TestNoteTagsAndType(t *testing.T) {
	t.Parallel()

	if got := domain.NoteTags([]string{"to read", " #focus ", "focus", "", "#", "a\tb"}); !slices.Equal(got, []string{"a-b", "focus", "to-read"}) {
		t.Fatalf("%q", got)
	}

	for k, want := range map[domain.Kind]string{
		domain.KindPDF: "pdf", domain.KindAnnotatedPDF: "pdf", domain.KindEPUB: "epub", domain.KindNotebook: "notebook",
	} {
		if got := domain.NoteType(k); got != want {
			t.Errorf("%s: %s", k, got)
		}
	}
}

// TestReadingOrder pins that ReadingOrder sorts highlights by their top-left rectangle and puts
// highlights without rectangles last, without changing the input slice.
func TestReadingOrder(t *testing.T) {
	t.Parallel()

	hs := []domain.Highlight{
		{ID: "none"},
		{ID: "low", Rects: []domain.Rect{{X: 1, Y: 50}}},
		{ID: "right", Rects: []domain.Rect{{X: 9, Y: 10}}},
		{ID: "left", Rects: []domain.Rect{{X: 5, Y: 30}, {X: 2, Y: 10}}},
	}
	got := domain.ReadingOrder(hs)

	ids := make([]string, len(got))
	for i, h := range got {
		ids[i] = h.ID
	}

	if !slices.Equal(ids, []string{"left", "right", "low", "none"}) || hs[0].ID != "none" {
		t.Fatalf("%q", ids)
	}
}

// TestNoteMarkdown pins the exact Markdown of a note: front matter with the escaped title, id,
// type, UTC modified time and counts, a one-line heading, quoted highlights per page with a colour
// tag, a no-text marker, and only the front matter and title for a note with no pages.
func TestNoteMarkdown(t *testing.T) {
	t.Parallel()

	n := domain.Note{
		Item: domain.Item{ID: "d1", Name: "Line\none \"quoted\"", Kind: domain.KindEPUB, Modified: time.Date(2026, 3, 4, 10, 20, 30, 0, time.FixedZone("x", 3600))},
		Pages: []domain.Page{{Number: 7, Highlights: []domain.Highlight{
			{Text: "first  \n\n  second\r\n", HasText: true, Color: "light blue"},
			{Text: "   ", HasText: true},
		}}},
	}

	want := `---
title: "Line\none \"quoted\""
remarkable-id: "d1"
type: epub
modified: 2026-03-04T09:20:30Z
pages: 1
highlights: 2
---

# Line one "quoted"

## Highlights

### Page 7

> first
>
>   second
>
> — p. 7 #highlight/light-blue

> (no text)
>
> — p. 7
`
	if got := n.Markdown(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// Nothing but the front matter and the title when there is nothing.
	empty := domain.Note{Item: domain.Item{ID: "d2", Name: "Empty.pdf", Kind: domain.KindPDF}}
	if got := empty.Markdown(); strings.Contains(got, "##") || strings.Contains(got, "modified") || !strings.HasSuffix(got, "---\n\n# Empty\n") {
		t.Fatalf("%q", got)
	}
}

// TestPageMarkdown pins the Markdown of a page for headings, body text and an empty page, the
// nested bullet, numbered and checkbox lists of a Paper Pro Move page, and lists of one family
// inside another.
func TestPageMarkdown(t *testing.T) {
	t.Parallel()

	p := domain.Page{Paragraphs: []domain.Paragraph{{Text: "Title", Style: domain.StyleHeading}, {Text: "body", Style: domain.StylePlain}}}
	if got := domain.PageMarkdown(p, "####"); got != "#### Title\n\nbody\n" {
		t.Fatalf("%q", got)
	}

	if got := domain.PageMarkdown(domain.Page{}, "#"); got != "" {
		t.Fatalf("%q", got)
	}
	// The lists of a Paper Pro Move page, three deep in each family, and an
	// older nested style that names no level.
	nested := domain.Page{Paragraphs: []domain.Paragraph{
		{Text: "Fcd", Style: domain.StyleBullet, Level: 1},
		{Text: "Gbfg", Style: domain.StyleBulletNested, Level: 2},
		{Text: "Gvb", Style: domain.StyleBulletNested, Level: 3},
		{Text: "old", Style: domain.StyleBulletNested},
		{Text: "Fg", Style: domain.StyleNumbered, Level: 1},
		{Text: "Fff", Style: domain.StyleNumberedNested, Level: 2},
		{Text: "V", Style: domain.StyleNumberedNested, Level: 3},
		{Text: "W", Style: domain.StyleNumberedNested, Level: 3},
		{Text: "X", Style: domain.StyleNumberedNested, Level: 2},
		{Text: "Y", Style: domain.StyleNumberedNested, Level: 3},
		{Text: "Z", Style: domain.StyleNumbered, Level: 1},
		{Text: "Gdg", Style: domain.StyleCheckbox, Level: 1},
		{Text: "Bgfd", Style: domain.StyleCheckboxNested, Level: 2},
		{Text: "Cgfb", Style: domain.StyleCheckboxDoneNested, Level: 3},
	}}

	want := "- Fcd\n  - Gbfg\n    - Gvb\n  - old\n" +
		"1. Fg\n   1. Fff\n      1. V\n      2. W\n   2. X\n      1. Y\n2. Z\n" +
		"- [ ] Gdg\n  - [ ] Bgfd\n    - [x] Cgfb\n"
	if got := domain.PageMarkdown(nested, "#"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// Lists of one family inside another: an item is indented to the text
	// of the item it hangs from, a nested line does not end the numbered
	// list above it, and an item two levels down is taken one level down.
	item := func(text string, style domain.ParagraphStyle, level int) domain.Paragraph {
		return domain.Paragraph{Text: text, Style: style, Level: level}
	}

	mixed := []domain.Paragraph{
		item("a", domain.StyleNumbered, 1),
		item("sub", domain.StyleBulletNested, 2),
		item("b", domain.StyleNumbered, 1),
		item("n", domain.StyleNumberedNested, 2),
		item("c", domain.StyleBulletNested, 3),
		item("d", domain.StyleNumberedNested, 2),
		item("task", domain.StyleCheckbox, 1),
		item("child", domain.StyleCheckboxNested, 2),
		item("deep", domain.StyleBulletNested, 3),
		item("e", domain.StyleBullet, 1),
		item("skip", domain.StyleBulletNested, 3),
	}
	for range 8 {
		mixed = append(mixed, item("x", domain.StyleNumbered, 1))
	}

	mixed = append(mixed, item("y", domain.StyleNumberedNested, 2))

	want = "1. a\n   - sub\n2. b\n   1. n\n      - c\n   2. d\n" +
		"- [ ] task\n  - [ ] child\n    - deep\n- e\n  - skip\n" +
		"1. x\n2. x\n3. x\n4. x\n5. x\n6. x\n7. x\n8. x\n"
	if got := domain.PageMarkdown(domain.Page{Paragraphs: mixed}, "#"); got != want+"   1. y\n" {
		t.Fatalf("got\n%s\nwant\n%s", got, want+"   1. y\n")
	}

	tenth := append(slices.Clone(mixed[11:19]), item("x", domain.StyleNumbered, 1), item("x", domain.StyleNumbered, 1), item("y", domain.StyleNumberedNested, 2))
	if got := domain.PageMarkdown(domain.Page{Paragraphs: tenth}, "#"); !strings.HasSuffix(got, "9. x\n10. x\n    1. y\n") {
		t.Fatalf("the item under the tenth: %q", got)
	}
	// Items that skip a level hang from the nearest shallower item and stay
	// siblings of each other; a list may start below the first level; blanks
	// before an item's text do not move where it starts.
	for _, c := range []struct {
		name  string
		items []domain.Paragraph
		want  string
	}{
		{"skipped level", []domain.Paragraph{
			item("a", domain.StyleNumbered, 1), item("b", domain.StyleNumberedNested, 3),
			item("c", domain.StyleNumberedNested, 3), item("d", domain.StyleNumberedNested, 3),
		}, "1. a\n   1. b\n   2. c\n   3. d\n"},
		{"back from a skip", []domain.Paragraph{
			item("a", domain.StyleBullet, 1), item("b", domain.StyleBulletNested, 3),
			item("c", domain.StyleBulletNested, 2), item("d", domain.StyleBulletNested, 3),
		}, "- a\n  - b\n  - c\n    - d\n"},
		{"starts deep", []domain.Paragraph{
			item("a", domain.StyleNumberedNested, 2), item("b", domain.StyleNumberedNested, 2),
			item("c", domain.StyleBulletNested, 3),
		}, "1. a\n2. b\n   - c\n"},
		{"leading blanks", []domain.Paragraph{
			item(" \ta", domain.StyleBullet, 1), item("  b", domain.StyleBulletNested, 2),
		}, "- a\n  - b\n"},
		// An empty paragraph between two lists of one kind ends the first:
		// the next takes the other delimiter, and the one after that the
		// first again, so no two neighbours join.
		{"parted numbered lists", []domain.Paragraph{
			item("a", domain.StyleNumbered, 1), item("", domain.StylePlain, 0),
			item("b", domain.StyleNumbered, 1), item("c", domain.StyleNumbered, 1),
			item("d", domain.StyleNumberedNested, 2), item("", domain.StylePlain, 0),
			item("e", domain.StyleNumbered, 1),
		}, "1. a\n\n1) b\n2) c\n   1. d\n\n1. e\n"},
		{"parted bullet lists", []domain.Paragraph{
			item("a", domain.StyleBullet, 1), item("", domain.StylePlain, 0),
			item("b", domain.StyleCheckbox, 1), item("c", domain.StyleBulletNested, 2),
		}, "- a\n\n* [ ] b\n  - c\n"},
		{"parted lists of two kinds", []domain.Paragraph{
			item("a", domain.StyleNumbered, 1), item("", domain.StylePlain, 0), item("b", domain.StyleBullet, 1),
		}, "1. a\n\n- b\n"},
		{"lists parted by text", []domain.Paragraph{
			item("a", domain.StyleNumbered, 1), item("note", domain.StylePlain, 0), item("b", domain.StyleNumbered, 1),
		}, "1. a\n\nnote\n\n1. b\n"},
		{"parted deep start", []domain.Paragraph{
			item("a", domain.StyleNumbered, 1), item(" ", domain.StylePlain, 0),
			item("b", domain.StyleNumberedNested, 2), item("c", domain.StyleNumbered, 1),
		}, "1. a\n\n1) b\n1) c\n"},
	} {
		if got := domain.PageMarkdown(domain.Page{Paragraphs: c.items}, "#"); got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", c.name, got, c.want)
		}
	}

	if got := domain.HighlightText(domain.Highlight{Text: "x"}); got != domain.NoText {
		t.Fatal(got)
	}
}

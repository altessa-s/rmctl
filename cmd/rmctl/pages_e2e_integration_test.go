//go:build integration && cgo

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

// End-to-end tests of the page commands and the richer put: real .rm pages
// written on a tablet, read and changed through the whole tool against the
// emulated cloud.

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/internal/clouddouble"
)

// tabletPage is a page the tablet wrote, from the corpus the wiring tests use.
func tabletPage(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "wiring", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}

	return data
}

// TestE2E_PagesRead pins that text, highlights, debug page and find --text read the pages of a
// seeded notebook and PDF, and that highlights notes are written once and then found unchanged.
func TestE2E_PagesRead(t *testing.T) {
	e := newE2E(t)
	e.register()
	e.cloud.Seed(t,
		clouddouble.Item{ID: "n0000000-0000-4000-8000-000000000001", Name: "Notes", Kind: clouddouble.Notebook,
			PageBodies: [][]byte{tabletPage(t, "Bold_Heading_Bullet_Normal.rm")}},
		clouddouble.Item{ID: "p0000000-0000-4000-8000-000000000001", Name: "Article", Kind: clouddouble.PDF,
			PageBodies: [][]byte{tabletPage(t, "Wikipedia_highlighted_p1.rm")}},
	)

	md := e.ok("text", "/Notes", "--format", "markdown")
	if !strings.Contains(md, "# ") || !strings.Contains(md, "- ") {
		t.Fatalf("text as markdown lacks a heading or a bullet:\n%s", md)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(e.ok("text", "/Notes", "--json")), &doc); err != nil {
		t.Fatal(err)
	}

	hl := e.ok("highlights", "/Article")
	if !strings.Contains(hl, "p.1") {
		t.Fatalf("highlights:\n%s", hl)
	}

	if note := e.ok("highlights", "/Article", "--format", "note"); !strings.Contains(note, "remarkable-path: \"/Article\"\n") ||
		!strings.Contains(note, "\n## Highlights\n\n### Page 1\n") {
		t.Fatalf("highlights --format note:\n%s", note)
	}
	// The whole library as notes: the notebook has no highlights; the
	// next run finds the article's note unchanged.
	vault := filepath.Join(t.TempDir(), "vault")
	if out := e.ok("highlights", "/", "-o", vault, "--incremental"); !strings.Contains(out, "written\t"+filepath.Join(vault, "Article.md")) ||
		!strings.Contains(out, "skipped\t"+filepath.Join(vault, "Notes.md")) {
		t.Fatalf("highlights /:\n%s", out)
	}

	if out := e.ok("highlights", "/", "-o", vault, "--incremental"); !strings.Contains(out, "unchanged\t"+filepath.Join(vault, "Article.md")) {
		t.Fatalf("highlights / again:\n%s", out)
	}

	if page := e.ok("debug", "page", "/Article"); !strings.Contains(page, "highlight") {
		t.Fatalf("debug page:\n%s", page)
	}

	if found := e.ok("find", "--text", strings.Fields(firstParagraph(t, e))[0]); !strings.Contains(found, "Notes") {
		t.Fatalf("find --text:\n%s", found)
	}
}

// firstParagraph is the first non-empty paragraph of /Notes, so the search
// below looks for a word the page really holds.
func firstParagraph(t *testing.T, e *e2e) string {
	t.Helper()

	for line := range strings.SplitSeq(e.ok("text", "/Notes"), "\n") {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "Page") {
			return strings.TrimSpace(line)
		}
	}

	t.Fatal("the notebook has no text")

	return ""
}

// TestE2E_Unmark pins that unmark needs --yes off a terminal and that afterwards the document keeps
// no highlights.
func TestE2E_Unmark(t *testing.T) {
	e := newE2E(t)
	e.register()
	e.cloud.Seed(t, clouddouble.Item{ID: "p0000000-0000-4000-8000-000000000002", Name: "Article", Kind: clouddouble.PDF,
		PageBodies: [][]byte{tabletPage(t, "Wikipedia_highlighted_p1.rm")}})

	if code, _, _ := e.rmctl("unmark", "/Article"); code != 2 {
		t.Fatalf("unmark without --yes: exit %d", code)
	}

	e.ok("unmark", "/Article", "--yes")

	if hl := e.ok("highlights", "/Article", "--json"); strings.Contains(hl, `"text"`) {
		t.Fatalf("highlights left after unmark:\n%s", hl)
	}
}

// TestE2E_PutNotebookReplaceDryRun pins that put --notebook makes a readable notebook, --dry-run
// changes nothing, --cover is stored, --replace warns that annotations are dropped without adding a
// document, and a failing file does not stop the others.
func TestE2E_PutNotebookReplaceDryRun(t *testing.T) {
	e := newE2E(t)
	e.register()
	e.ok("mkdir", "/Inbox", "--yes")

	dir := t.TempDir()

	note := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(note, []byte("# Plan\n\n- first\n- second\n\nBody text.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	e.ok("put", note, "/Inbox", "--notebook", "--device", "move", "--yes")

	if text := e.ok("text", "/Inbox/plan"); !strings.Contains(text, "Plan") || !strings.Contains(text, "second") {
		t.Fatalf("notebook text:\n%s", text)
	}

	if meta := e.names()["plan"]; meta == nil || meta["type"] != "DocumentType" {
		t.Fatalf("notebook metadata %v", meta)
	}

	paper := localPDF(t, "paper.pdf", 2)

	before := len(e.cloud.Records(t))
	if out := e.ok("put", paper, "/Inbox", "--dry-run"); out == "" || len(e.cloud.Records(t)) != before {
		t.Fatalf("a dry run uploaded: %q", out)
	}

	e.ok("put", paper, "/Inbox", "--cover", "first", "--yes")

	id := ""

	for _, rec := range e.cloud.Records(t) {
		if e.cloud.Metadata(t, rec.DocumentID)["visibleName"] == "paper" {
			id = rec.DocumentID
		}
	}

	content, ok := e.cloud.File(t, id, id+".content")
	if !ok || !strings.Contains(string(content), `"coverPageNumber":0`) {
		t.Fatalf("--cover first: %s", content)
	}

	_, _, errOut := e.rmctl("put", localPDF(t, "paper.pdf", 3), "/Inbox", "--replace", "--yes")
	if !strings.Contains(errOut, "annotations are dropped") {
		t.Fatalf("no warning on replace: %q", errOut)
	}

	if after := len(e.cloud.Records(t)); after != before+1 {
		t.Fatalf("replace added a document: %d → %d", before, after)
	}

	// Several files: one fails, the others land, and the command says so.
	good := localPDF(t, "good.pdf", 1)

	empty := filepath.Join(dir, "empty.pdf")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if code, _, _ := e.rmctl("put", good, empty, "--to", "/Inbox", "--yes"); code != 1 {
		t.Fatalf("a failed file in a batch: exit %d", code)
	}

	if e.names()["good"] == nil {
		t.Fatal("the good file of the batch was not uploaded")
	}
}

// mixedPages combines tablet-written pages, a legacy header, damaged bytes and an untouched page.
func mixedPages(t *testing.T) string {
	t.Helper()

	const id = "ae000000-0000-4000-8000-000000000001"

	files := map[string][]byte{
		id + ".metadata":  []byte(`{"visibleName":"Mixed","type":"DocumentType","lastModified":"1700000000000"}`),
		id + ".content":   []byte(`{"fileType":"notebook","formatVersion":1,"pages":["before","old","bad","absent","after","marks"]}`),
		id + "/before.rm": tabletPage(t, "Bold_Heading_Bullet_Normal.rm"),
		id + "/old.rm":    []byte("reMarkable .lines file, version=5          "),
		id + "/bad.rm":    []byte("damaged"),
		id + "/after.rm":  tabletPage(t, "Bold_Heading_Bullet_Normal.rm"),
		id + "/marks.rm":  tabletPage(t, "Wikipedia_highlighted_p1.rm"),
	}
	// Create only file entries, as a device archive does.
	var buf bytes.Buffer

	archive := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err = w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "mixed.rmdoc")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// TestE2E_UnreadablePages pins the warnings, placeholders and blanks that text and highlights give
// for an archive with an old-format page and a damaged page, from a local file and from the cloud.
func TestE2E_UnreadablePages(t *testing.T) {
	e := newE2E(t)
	e.register()

	archive := mixedPages(t)
	e.ok("put", archive, "/", "--yes")

	const (
		first    = "page 2 (old) is of a format this rmctl does not read"
		warnings = "Mixed: " + first + "; skipping its text\nMixed: page 3 (bad) does not parse; skipping its text\n"
	)

	for _, query := range []string{archive, "/Mixed"} {
		for _, cmd := range []string{"text", "highlights"} {
			args := []string{cmd, query, "--json"}
			for _, flags := range [][]string{nil, {"--unreadable-pages", "Placeholder"}, {"--unreadable-pages", "BLANK"}} {
				code, out, stderr := e.rmctl(append(slices.Clone(args), flags...)...)
				if code != 0 || stderr != warnings || !strings.Contains(out, `"unreadable_pages": 2`) || !strings.Contains(out, `"missing_pages": 1`) {
					t.Fatalf("%s %v: exit %d\n%s%s", query, flags, code, out, stderr)
				}

				if cmd == "text" && strings.Count(out, "B is a letter of the alphabet") != 2 ||
					cmd == "highlights" && (!strings.Contains(out, "The reMarkable uses electronic paper") || !strings.Contains(out, `"page": 6`)) {
					t.Fatalf("%s lost readable content: %s", cmd, out)
				}
			}

			code, out, stderr := e.rmctl(cmd, query, "--page", "bad,old", "--unreadable-pages", "Strict")
			if code != 1 || out != "" || !strings.HasSuffix(stderr, first+"\n") || strings.Count(stderr, first) != 1 {
				t.Fatalf("strict %s: exit %d %q %q", cmd, code, out, stderr)
			}

			code, out, stderr = e.rmctl(cmd, query, "--page", "absent", "--json", "--unreadable-pages", "strict")
			if code != 0 || stderr != "" || !strings.Contains(out, `"missing_pages": 1`) || !strings.Contains(out, `"unreadable_pages": 0`) {
				t.Fatalf("absent page: exit %d %q %q", code, out, stderr)
			}
		}
	}
}

// TestE2E_HighlightsRetryPartialNote pins that a rerun of highlights over a partly unreadable note
// writes the same one note both times and warns about the same pages.
func TestE2E_HighlightsRetryPartialNote(t *testing.T) {
	e := newE2E(t)
	e.register()
	e.ok("put", mixedPages(t), "/", "--yes")
	dir := t.TempDir()

	args := []string{"highlights", "/", "-o", dir, "--incremental", "--json"}
	for range 2 {
		code, out, stderr := e.rmctl(args...)
		if code != 0 || !strings.Contains(out, `"written": 1`) || !strings.Contains(out, `"unreadable_pages": 2`) || !strings.Contains(out, `"missing_pages": 1`) ||
			!strings.Contains(stderr, "/Mixed: page 2 (old)") || !strings.Contains(stderr, "/Mixed: page 3 (bad)") {
			t.Fatalf("partial note: exit %d, %s%s", code, out, stderr)
		}
	}

	code, out, _ := e.rmctl(append(args, "--unreadable-pages", "strict")...)
	if code != 1 || !strings.Contains(out, `"failed": 1`) || !strings.Contains(out, "page 2 (old) is of a format this rmctl does not read") {
		t.Fatalf("strict reused a partial note: exit %d %s", code, out)
	}
}

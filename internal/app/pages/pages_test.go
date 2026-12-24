// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package pages_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/altessa-s/rmctl/internal/app/library"
	"github.com/altessa-s/rmctl/internal/app/pages"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
	"github.com/altessa-s/rmctl/internal/porttest"
)

// hookRoots runs before on the second Root call: between a use case's first
// look at the library and its commit.
type hookRoots struct {
	*porttest.Cloud
	mu     sync.Mutex
	n      int
	before func()
}

// Root counts the calls and runs the before hook on the second one, then returns the cloud's root.
func (h *hookRoots) Root(ctx context.Context) (port.RootState, error) {
	h.mu.Lock()
	h.n++
	fire := h.n == 2 && h.before != nil
	h.mu.Unlock()

	if fire {
		h.before()
	}

	return h.Cloud.Root(ctx)
}

// fixture is a pages service over an in-memory cloud, page parser and file system, with the hooked
// cloud kept for tests.
type fixture struct {
	cloud *porttest.Cloud
	roots *hookRoots
	pages *porttest.Pages
	files *porttest.MemFiles
	svc   *pages.Service
}

// newFixture builds a fixture holding the given documents.
func newFixture(t testing.TB, docs ...porttest.Doc) *fixture {
	t.Helper()

	c := porttest.NewCloud()
	c.Add(docs...)

	p := porttest.NewPages()
	files := porttest.NewMemFiles()
	roots := &hookRoots{Cloud: c}
	lib := library.New(roots, c, c)
	svc := pages.New(lib, pages.NewReader(lib, p), p, p, c, c, files, porttest.NewIDs("nb"), porttest.NewClock(porttest.Epoch))

	return &fixture{cloud: c, roots: roots, pages: p, files: files, svc: svc}
}

// without is the root without the record of id.
func without(records []domain.Record, id domain.ItemID) []domain.Record {
	return slices.DeleteFunc(slices.Clone(records), func(r domain.Record) bool { return r.ID == id })
}

// para returns one plain paragraph with the text.
func para(text string) []domain.Paragraph {
	return []domain.Paragraph{{Text: text, Style: domain.StylePlain}}
}

// marked returns the bytes of a page with no text and one highlight per id.
func marked(ids ...string) []byte {
	hs := make([]domain.Highlight, len(ids))
	for i, id := range ids {
		hs[i] = domain.Highlight{ID: id, Text: "text " + id, HasText: true}
	}

	return porttest.PageBytes(nil, hs, 0)
}

// library3 returns the documents most tests use: a folder, a three-page notebook, a PDF with
// highlights, a PDF without pages and a trashed PDF.
func library3() []porttest.Doc {
	return []porttest.Doc{
		{ID: "f1", Name: "Books", Folder: true},
		{ID: "n1", Name: "Diary", Pages: [][]byte{
			porttest.PageBytes(para("one"), nil, 0), porttest.PageBytes(para("two"), nil, 2), porttest.PageBytes(para("three"), nil, 0),
		}},
		{ID: "p1", Name: "Paper", Ext: "pdf", Parent: "f1", Pages: [][]byte{marked("1:1", "1:2"), porttest.PageBytes(para("note"), nil, 0), marked("1:3")}},
		{ID: "p2", Name: "Plain", Ext: "pdf"},
		{ID: "t1", Name: "Binned", Ext: "pdf", Trashed: true, Pages: [][]byte{marked("1:9")}},
	}
}

// texts returns the paragraph texts of all the pages in order.
func texts(ps []domain.Page) []string {
	var out []string

	for _, p := range ps {
		for _, para := range p.Paragraphs {
			out = append(out, para.Text)
		}
	}

	return out
}

// TestPagesInOrder pins that Pages reads a notebook by path and returns its three pages in order,
// numbered from 1 with their page ids.
func TestPagesInOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)

	got, err := f.svc.Pages(t.Context(), "/Diary", nil, port.UnreadableStrict)
	if err != nil {
		t.Fatal(err)
	}

	if got.Item.ID != "n1" || len(got.Pages) != 3 || !slices.Equal(texts(got.Pages), []string{"one", "two", "three"}) {
		t.Fatalf("%+v", got)
	}

	for i, p := range got.Pages {
		if p.Number != i+1 || p.ID != porttest.PageID(i) {
			t.Fatalf("page %d: %+v", i, p)
		}
	}

	if got.Pages[1].Stats.Strokes != 2 {
		t.Fatalf("%+v", got.Pages[1].Stats)
	}
}

// TestPagesSelected pins that Pages with a selection by number or page id returns only those pages,
// and that out-of-range or unknown selectors return ErrNotFound.
func TestPagesSelected(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)

	got, err := f.svc.Pages(t.Context(), "n1", []string{"3", porttest.PageID(0)}, port.UnreadableStrict)
	if err != nil || !slices.Equal(texts(got.Pages), []string{"one", "three"}) {
		t.Fatalf("%v %v", texts(got.Pages), err)
	}

	for _, sel := range []string{"0", "4", "nope"} {
		if _, err := f.svc.Pages(t.Context(), "n1", []string{sel}, port.UnreadableStrict); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", sel, err)
		}
	}
}

// TestPagesOfOtherDocuments pins that a PDF without .rm files yields empty pages marked missing, a
// trashed document is still read, and a folder returns ErrUnsupportedFile.
func TestPagesOfOtherDocuments(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	// A PDF without .rm pages has the pages its .content names, empty.
	got, err := f.svc.Pages(t.Context(), "/Plain", nil, port.UnreadableStrict)
	if err != nil || len(got.Pages) != 1 || len(got.Pages[0].Paragraphs) != 0 || !got.Pages[0].Missing {
		t.Fatalf("%+v %v", got, err)
	}
	// A document in the trash is still read.
	if got, err = f.svc.Pages(t.Context(), "t1", nil, port.UnreadableStrict); err != nil || len(got.Pages[0].Highlights) != 1 {
		t.Fatalf("%+v %v", got, err)
	}

	if _, err := f.svc.Pages(t.Context(), "/Books", nil, port.UnreadableStrict); !errors.Is(err, domain.ErrUnsupportedFile) {
		t.Fatalf("a folder: %v", err)
	}

	if _, err := f.svc.Pages(t.Context(), "/Nope", nil, port.UnreadableStrict); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}

	if _, err := f.svc.Pages(t.Context(), "/", nil, port.UnreadableStrict); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the top level: %v", err)
	}
}

// Without a .content that names its pages, a document's .rm files are its
// pages, in index order.
func TestPagesWithoutOrder(t *testing.T) {
	t.Parallel()

	c := porttest.NewCloud()
	body := porttest.PageBytes(para("loose"), nil, 0)
	page := c.Put("n9/page-a.rm", body)
	nested := c.Put("n9/page-a/attachment.rm", body)
	c.Add(porttest.Doc{ID: "n9", Name: "Loose", Ext: "epub", Extra: []domain.File{page, nested}})

	p := porttest.NewPages()
	lib := library.New(c, c, c)
	svc := pages.New(lib, pages.NewReader(lib, p), p, p, c, c, porttest.NewMemFiles(), porttest.NewIDs("x"), porttest.NewClock(porttest.Epoch))

	got, err := svc.Pages(t.Context(), "n9", nil, port.UnreadableStrict)
	if err != nil || len(got.Pages) != 1 || got.Pages[0].ID != "page-a" || got.Pages[0].Missing {
		t.Fatalf("%+v %v", got, err)
	}
}

// The .content decides which .rm files are pages: one it does not list is
// not a page, and a notebook whose pages were all deleted has none, not the
// .rm files they left behind.
func TestPagesFollowTheContent(t *testing.T) {
	t.Parallel()

	const (
		oneLive = `{"formatVersion":2,"cPages":{"pages":[` +
			`{"id":"p1","idx":{"timestamp":"1:2","value":"ba"}},` +
			`{"id":"p2","idx":{"timestamp":"1:2","value":"bb"},"deleted":{"timestamp":"1:3","value":1}}]}}`
		allDeleted = `{"formatVersion":2,"cPages":{"pages":[` +
			`{"id":"p1","idx":{"timestamp":"1:2","value":"ba"},"deleted":{"timestamp":"1:3","value":1}},` +
			`{"id":"p2","idx":{"timestamp":"1:2","value":"bb"},"deleted":{"timestamp":"1:3","value":1}}]}}`
	)
	for content, want := range map[string][]string{oneLive: {"p1"}, allDeleted: nil} {
		c := porttest.NewCloud()
		rec := c.Record(porttest.Doc{ID: "n8", Name: "Pruned", Pages: [][]byte{
			porttest.PageBytes(para("kept"), nil, 0), porttest.PageBytes(para("gone"), nil, 0),
		}})

		files, err := c.Files(t.Context(), rec)
		if err != nil {
			t.Fatal(err)
		}

		for i, f := range files {
			if f.Name == "n8.content" {
				files[i] = c.Put("n8.content", []byte(content))
			}
		}

		files = append(files, c.Put("n8/stray.rm", porttest.PageBytes(para("stray"), nil, 0)))

		rec, err = c.PutIndex(t.Context(), "n8", files)
		if err != nil {
			t.Fatal(err)
		}

		c.SetRoot([]domain.Record{rec})

		p := porttest.NewPages()
		lib := library.New(c, c, c)
		svc := pages.New(lib, pages.NewReader(lib, p), p, p, c, c, porttest.NewMemFiles(), porttest.NewIDs("x"), porttest.NewClock(porttest.Epoch))

		got, err := svc.Pages(t.Context(), "n8", nil, port.UnreadableStrict)
		if err != nil {
			t.Fatal(err)
		}

		var ids []string
		for _, page := range got.Pages {
			ids = append(ids, page.ID)
		}

		if !slices.Equal(ids, want) {
			t.Errorf("pages %v, want %v", ids, want)
		}
	}
}

// TestPagesFailures pins that cloud failures and page parse failures are returned, and that each
// unreadable-page policy handles an unsupported page as documented.
func TestPagesFailures(t *testing.T) {
	t.Parallel()

	for _, method := range []string{"Root", "Read"} {
		f := newFixture(t, library3()...)
		boom := errors.New(method + " failed")

		f.cloud.Fail[method] = boom
		if _, err := f.svc.Pages(t.Context(), "n1", nil, port.UnreadableStrict); !errors.Is(err, boom) {
			t.Errorf("%s: %v", method, err)
		}
	}

	f := newFixture(t, library3()...)

	f.pages.Fail["ReadPage"] = domain.ErrPagesUnsupported
	for _, policy := range []port.Unreadable{port.UnreadableStrict, port.UnreadablePlaceholder, port.UnreadableBlank} {
		if _, err := f.svc.Pages(t.Context(), "n1", nil, policy); !errors.Is(err, domain.ErrPagesUnsupported) {
			t.Fatalf("%s: %v", policy, err)
		}
	}

	bad := newFixture(t, porttest.Doc{ID: "b1", Name: "Bad", Pages: [][]byte{[]byte("not a page")}})

	var malformed *domain.MalformedFileError
	if _, err := bad.svc.Pages(t.Context(), "b1", nil, port.UnreadableStrict); !errors.As(err, &malformed) || !strings.Contains(err.Error(), "page 1") {
		t.Fatal(err)
	}
}

// TestUnmark pins that Unmark erases the three highlights on two pages of a PDF, rewrites only the
// changed files, and leaves the other files and the document metadata alone.
func TestUnmark(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	before, _, _ := library.New(f.cloud, f.cloud, f.cloud).Load(t.Context())
	old, _ := before.Get("p1")

	report, err := f.svc.Unmark(t.Context(), "/Books/Paper", nil)
	if err != nil {
		t.Fatal(err)
	}

	if report.Erased != 3 || report.Pages != 2 || report.Item.ID != "p1" {
		t.Fatalf("%+v", report)
	}

	after, _, _ := library.New(f.cloud, f.cloud, f.cloud).Load(t.Context())

	cur, _ := after.Get("p1")
	if cur.Hash == old.Hash {
		t.Fatal("the index did not change")
	}
	// The unmarked pages changed; every other file kept its hash.
	changed := 0

	for _, f := range cur.Files {
		prev, _ := oldFile(old, f.Name)
		if prev.Hash != f.Hash {
			changed++
		}
	}

	if changed != 3 { // two pages and the metadata
		t.Fatalf("%d files changed", changed)
	}

	got, err := f.svc.Pages(t.Context(), "p1", nil, port.UnreadableStrict)
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range got.Pages {
		if len(p.Highlights) != 0 {
			t.Fatalf("page %d kept %d highlights", p.Number, len(p.Highlights))
		}
	}

	meta := map[string]any{}
	mf, _ := cur.File("metadata")

	data, _ := f.cloud.Blob(mf.Hash)
	if err := json.Unmarshal(data, &meta); err != nil || meta["version"] != float64(2) || meta["metadatamodified"] != true {
		t.Fatalf("%v %v", meta, err)
	}
	// Nothing is left to erase: the second run writes nothing.
	commits := f.cloud.Count("CommitRoot")
	if report, err = f.svc.Unmark(t.Context(), "p1", nil); err != nil || report.Erased != 0 {
		t.Fatalf("%+v %v", report, err)
	}

	if f.cloud.Count("CommitRoot") != commits {
		t.Fatal("an unmark with nothing marked wrote a root")
	}
}

// oldFile returns the file with the given name from the item and whether it was there.
func oldFile(it domain.Item, name string) (domain.File, bool) {
	for _, f := range it.Files {
		if f.Name == name {
			return f, true
		}
	}

	return domain.File{}, false
}

// TestUnmarkSelectedPagesAndConflict pins that Unmark limited to page 3 erases only its highlight,
// and that a root conflict on commit is retried and still succeeds.
func TestUnmarkSelectedPagesAndConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	f.cloud.Conflicts = 1

	report, err := f.svc.Unmark(t.Context(), "p1", []string{"3"})
	if err != nil || report.Erased != 1 || report.Pages != 1 {
		t.Fatalf("%+v %v", report, err)
	}

	got, _ := f.svc.Pages(t.Context(), "p1", nil, port.UnreadableStrict)
	if len(got.Pages[0].Highlights) != 2 || len(got.Pages[2].Highlights) != 0 {
		t.Fatalf("%+v", got.Pages)
	}
}

// The tablet syncs a new stroke onto the page while unmark is writing it:
// the root moved, so unmark reads the page again and erases on top of the
// stroke, which survives.
func TestUnmarkKeepsAStrokeSyncedMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	f.cloud.Conflicts = 1
	f.cloud.OnConflict = func() {
		paper := library3()[2]
		paper.Pages[2] = porttest.PageBytes(nil, []domain.Highlight{{ID: "1:3", Text: "text 1:3", HasText: true}}, 1)
		f.cloud.SetRoot(append(without(f.cloud.Records(), "p1"), f.cloud.Record(paper)))
	}

	report, err := f.svc.Unmark(t.Context(), "p1", []string{"3"})
	if err != nil || report.Erased != 1 || report.Pages != 1 {
		t.Fatalf("%+v %v", report, err)
	}

	got, err := f.svc.Pages(t.Context(), "p1", nil, port.UnreadableStrict)
	if err != nil {
		t.Fatal(err)
	}

	if page := got.Pages[2]; len(page.Highlights) != 0 || page.Stats.Strokes != 1 {
		t.Fatalf("page 3: %+v", page)
	}

	if len(got.Pages[0].Highlights) != 2 {
		t.Fatalf("page 1: %+v", got.Pages[0])
	}
}

// TestUnmarkRefuses pins that Unmark refuses a trashed document, a folder and an unknown page, and
// returns the error of a failing highlight read or erase.
func TestUnmarkRefuses(t *testing.T) {
	t.Parallel()

	f := newFixture(t, library3()...)
	if _, err := f.svc.Unmark(t.Context(), "t1", nil); !errors.Is(err, domain.ErrInTrash) {
		t.Fatalf("trashed: %v", err)
	}

	if _, err := f.svc.Unmark(t.Context(), "/Books", nil); !errors.Is(err, domain.ErrUnsupportedFile) {
		t.Fatalf("folder: %v", err)
	}

	if _, err := f.svc.Unmark(t.Context(), "p1", []string{"9"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("page: %v", err)
	}

	for _, method := range []string{"Highlights", "Erase"} {
		g := newFixture(t, library3()...)
		boom := errors.New(method)

		g.pages.Fail[method] = boom
		if _, err := g.svc.Unmark(t.Context(), "p1", nil); !errors.Is(err, boom) {
			t.Errorf("%s: %v", method, err)
		}
	}

	for _, method := range []string{"Upload", "PutIndex", "Read", "Root"} {
		g := newFixture(t, library3()...)
		boom := errors.New(method)

		g.cloud.Fail[method] = boom
		if _, err := g.svc.Unmark(t.Context(), "p1", nil); !errors.Is(err, boom) {
			t.Errorf("%s: %v", method, err)
		}
	}
}

// A document that leaves the library between the read and the commit is
// not resurrected.
func TestUnmarkVanished(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)

	f.roots.before = func() { f.cloud.SetRoot(without(f.cloud.Records(), "p1")) }
	if _, err := f.svc.Unmark(t.Context(), "p1", nil); !errors.Is(err, domain.ErrVanished) {
		t.Fatalf("%v", err)
	}
}

// TestNotebookFromMarkdown pins that a Markdown file becomes a notebook named after the file, in
// the given folder with the given tags, with one drawn page.
func TestNotebookFromMarkdown(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	f.files.Write("/in/notes.md", []byte("# Title\n\nSome *text* here.\n\n- one\n- two\n\n1. first\n"))

	it, err := f.svc.Notebook(t.Context(), "/in/notes.md", "/Books", port.NotebookOptions{Tags: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}

	if it.Name != "notes" || it.Parent != "f1" || it.Kind != domain.KindNotebook || !slices.Equal(it.Tags, []string{"work"}) {
		t.Fatalf("%+v", it)
	}

	if len(f.pages.Drafts) != 1 {
		t.Fatalf("%d pages", len(f.pages.Drafts))
	}

	d := f.pages.Drafts[0]
	if d.Sheet != domain.SheetOf(domain.DeviceRM2) || d.Column != domain.ColumnWide || d.Paragraphs[0].Style != domain.StyleHeading || d.Author == [16]byte{} {
		t.Fatalf("%+v", d)
	}

	got, err := f.svc.Pages(t.Context(), string(it.ID), nil, port.UnreadableStrict)
	if err != nil || len(got.Pages) != 1 || texts(got.Pages)[0] != "Title" {
		t.Fatalf("%+v %v", got, err)
	}

	cf, _ := got.Item.File("content")

	content, _ := f.cloud.Blob(cf.Hash)
	if !strings.Contains(string(content), `"formatVersion":2`) || !strings.Contains(string(content), `"tags":[{"name":"work"`) {
		t.Fatalf("%s", content)
	}

	pd, ok := got.Item.File("pagedata")
	if body, _ := f.cloud.Blob(pd.Hash); !ok || string(body) != "Blank\n" {
		t.Fatalf("pagedata %q", body)
	}
}

// TestNotebookFromText pins that a long text file becomes a notebook of several pages, named by
// option and placed at the top when no folder is given.
func TestNotebookFromText(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)

	var long strings.Builder
	for range 200 {
		long.WriteString("a line of text\n")
	}

	f.files.Write("/in/long.txt", []byte(long.String()))

	it, err := f.svc.Notebook(t.Context(), "/in/long.txt", "", port.NotebookOptions{Name: "Long", Device: domain.DeviceMove})
	if err != nil {
		t.Fatal(err)
	}

	if it.Name != "Long" || it.Parent != domain.RootID || len(f.pages.Drafts) < 2 {
		t.Fatalf("%+v %d pages", it, len(f.pages.Drafts))
	}

	if f.pages.Drafts[0].Sheet != domain.SheetOf(domain.DeviceMove) || f.pages.Drafts[0].Column != domain.ColumnNarrow {
		t.Fatalf("%+v", f.pages.Drafts[0])
	}
}

// A destination folder gone between the read and the commit sends the
// notebook to the top level instead.
func TestNotebookDiverts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	f.files.Write("/in/n.md", []byte("x"))
	f.roots.before = func() { f.cloud.SetRoot(without(f.cloud.Records(), "f1")) }

	it, err := f.svc.Notebook(t.Context(), "/in/n.md", "/Books", port.NotebookOptions{})
	if err != nil || it.Parent != domain.RootID {
		t.Fatalf("%+v %v", it, err)
	}

	mf, _ := it.File("metadata")

	data, _ := f.cloud.Blob(mf.Hash)
	if !strings.Contains(string(data), `"parent":""`) {
		t.Fatalf("%s", data)
	}
	// A failure to rewrite the metadata fails the notebook.
	g := newFixture(t, library3()...)
	g.files.Write("/in/n.md", []byte("x"))

	g.roots.before = func() {
		g.cloud.SetRoot(without(g.cloud.Records(), "f1"))
		g.cloud.Fail["Upload"] = errors.New("upload")
	}
	if _, err := g.svc.Notebook(t.Context(), "/in/n.md", "/Books", port.NotebookOptions{}); err == nil {
		t.Fatal("a failed diversion succeeded")
	}

	h := newFixture(t, library3()...)
	h.files.Write("/in/n.md", []byte("x"))

	h.roots.before = func() {
		h.cloud.SetRoot(without(h.cloud.Records(), "f1"))
		h.cloud.Fail["PutIndex"] = errors.New("index")
	}
	if _, err := h.svc.Notebook(t.Context(), "/in/n.md", "/Books", port.NotebookOptions{}); err == nil {
		t.Fatal("a failed diversion succeeded")
	}
}

// TestNotebookRefuses pins that Notebook refuses non-text files, tables, invalid UTF-8, empty
// names, oversized and directory inputs, unknown devices and a document as destination, and returns
// every upload and commit failure.
func TestNotebookRefuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	f.files.Write("/in/a.pdf", []byte("x"))
	f.files.Write("/in/table.md", []byte("| a | b |\n"))
	f.files.Write("/in/bad.txt", []byte("\xff\xfe"))
	f.files.Write("/in/.md", []byte("x"))
	f.files.Write("/in/ok.md", []byte("x"))
	f.files.Write("/in/big.txt", make([]byte, pages.MaxText+1))

	if err := f.files.MkdirAll("/in/dir.md"); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]error{
		"/in/a.pdf": domain.ErrUnsupportedFile, "/in/table.md": domain.ErrUnsupportedFile, "/in/bad.txt": domain.ErrUnsupportedFile,
		"/in/missing.md": domain.ErrNotFound, "/in/.md": domain.ErrEmptyName, "/in/big.txt": domain.ErrUnsupportedFile,
		"/in/dir.md": domain.ErrUnsupportedFile,
	} {
		if _, err := f.svc.Notebook(t.Context(), path, "", port.NotebookOptions{}); !errors.Is(err, want) {
			t.Errorf("%s: %v", path, err)
		}
	}

	if _, err := f.svc.Notebook(t.Context(), "/in/ok.md", "", port.NotebookOptions{Device: "kindle"}); !errors.Is(err, domain.ErrUnsupportedFile) {
		t.Fatalf("device: %v", err)
	}

	if _, err := f.svc.Notebook(t.Context(), "/in/ok.md", "/Paper", port.NotebookOptions{}); err == nil {
		t.Fatal("a document as the destination")
	}

	for _, method := range []string{"WritePage"} {
		g := newFixture(t, library3()...)
		g.files.Write("/in/ok.md", []byte("x"))

		boom := errors.New(method)

		g.pages.Fail[method] = boom
		if _, err := g.svc.Notebook(t.Context(), "/in/ok.md", "", port.NotebookOptions{}); !errors.Is(err, boom) {
			t.Errorf("%s: %v", method, err)
		}
	}

	for _, method := range []string{"Upload", "PutIndex", "Root", "CommitRoot"} {
		g := newFixture(t, library3()...)
		g.files.Write("/in/ok.md", []byte("x"))

		boom := errors.New(method)

		g.cloud.Fail[method] = boom
		if _, err := g.svc.Notebook(t.Context(), "/in/ok.md", "", port.NotebookOptions{}); !errors.Is(err, boom) {
			t.Errorf("%s: %v", method, err)
		}
	}

	g := newFixture(t, library3()...)

	g.files.Fail["Stat"] = errors.New("stat")
	if _, err := g.svc.Notebook(t.Context(), "/in/ok.md", "", port.NotebookOptions{}); err == nil {
		t.Fatal("stat failure")
	}
}

// TestNewPanics pins that pages.NewReader and pages.New panic when any dependency is nil.
func TestNewPanics(t *testing.T) {
	t.Parallel()

	c := porttest.NewCloud()
	p := porttest.NewPages()
	lib := library.New(c, c, c)
	r := pages.NewReader(lib, p)
	files, ids, clk := porttest.NewMemFiles(), porttest.NewIDs("x"), porttest.NewClock(porttest.Epoch)

	for i, fn := range []func(){
		func() { pages.NewReader(nil, p) },
		func() { pages.NewReader(lib, nil) },
		func() { pages.New(nil, r, p, p, c, c, files, ids, clk) },
		func() { pages.New(lib, nil, p, p, c, c, files, ids, clk) },
		func() { pages.New(lib, r, nil, p, c, c, files, ids, clk) },
		func() { pages.New(lib, r, p, nil, c, c, files, ids, clk) },
		func() { pages.New(lib, r, p, p, nil, c, files, ids, clk) },
		func() { pages.New(lib, r, p, p, c, nil, files, ids, clk) },
		func() { pages.New(lib, r, p, p, c, c, nil, ids, clk) },
		func() { pages.New(lib, r, p, p, c, c, files, nil, clk) },
		func() { pages.New(lib, r, p, p, c, c, files, ids, nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("constructor %d did not panic", i)
				}
			}()

			fn()
		}()
	}
}

// TestContains pins that Contains matches text case-insensitively in paragraphs and highlights, and
// does not match absent or hidden text.
func TestContains(t *testing.T) {
	t.Parallel()

	ps := []domain.Page{{Paragraphs: para("Hello World")}, {Highlights: []domain.Highlight{{Text: "marked PASSAGE", HasText: true}, {Text: "hidden"}}}}
	for text, want := range map[string]bool{"world": true, "passage": true, "hidden": false, "absent": false} {
		if pages.Contains(ps, text) != want {
			t.Errorf("%s", text)
		}
	}
}

// A plan does everything Notebook does before the upload — reads, parses,
// lays out and writes the pages, resolves the folder — and nothing after.
func TestPlanNotebook(t *testing.T) {
	t.Parallel()
	f := newFixture(t, library3()...)
	f.files.Write("/in/notes.md", []byte("# Title\n\n- one\n"))
	records := f.cloud.Records()
	uploads, commits := f.cloud.Count("Upload"), f.cloud.Count("CommitRoot")

	it, err := f.svc.PlanNotebook(t.Context(), "/in/notes.md", "/Books", port.NotebookOptions{Device: domain.DeviceMove})
	if err != nil || it.Name != "notes" || it.Parent != "f1" || it.Kind != domain.KindNotebook || it.ID != "" {
		t.Fatalf("%+v %v", it, err)
	}

	if len(f.pages.Drafts) != 1 || f.pages.Drafts[0].Sheet != domain.SheetOf(domain.DeviceMove) {
		t.Fatalf("the pages were not laid out: %+v", f.pages.Drafts)
	}

	if f.cloud.Count("Upload") != uploads || f.cloud.Count("CommitRoot") != commits || !slices.Equal(f.cloud.Records(), records) {
		t.Fatal("a plan changed the library")
	}
	// Each check of the upload is a check of the plan.
	f.files.Write("/in/table.md", []byte("| a | b |\n|---|---|\n"))

	for _, tc := range []struct{ local, dest string }{
		{"/in/missing.md", ""},
		{"/in/table.md", ""},
		{"/in/notes.md", "/Nope"},
	} {
		if _, err := f.svc.PlanNotebook(t.Context(), tc.local, tc.dest, port.NotebookOptions{}); err == nil {
			t.Errorf("%s into %q: planned", tc.local, tc.dest)
		}
	}

	if _, err := f.svc.PlanNotebook(t.Context(), "/in/notes.md", "", port.NotebookOptions{Device: "kindle"}); err == nil {
		t.Error("an unknown device planned")
	}
}

// The highlighter leaves strokes as well as highlights: unmark erases a page
// of marker strokes alone, and the report tells the two apart.
func TestUnmarkCountsMarkerStrokes(t *testing.T) {
	t.Parallel()

	hl := []domain.Highlight{{ID: "1:1", Text: "words", HasText: true}}
	f := newFixture(t, porttest.Doc{ID: "m1", Name: "Marked", Ext: "pdf", Pages: [][]byte{
		porttest.MarkedPageBytes(nil, nil, 2, []string{"2:1", "2:2"}),
		porttest.MarkedPageBytes(nil, hl, 1, []string{"2:3"}),
		porttest.PageBytes(para("clean"), nil, 0),
	}})

	report, err := f.svc.Unmark(t.Context(), "m1", nil)
	if err != nil || report.Erased != 4 || report.Highlights != 1 || report.Strokes != 3 || report.Pages != 2 {
		t.Fatalf("%+v %v", report, err)
	}

	got, err := f.svc.Pages(t.Context(), "m1", nil, port.UnreadableStrict)
	if err != nil {
		t.Fatal(err)
	}

	for _, pg := range got.Pages {
		if pg.Stats.Marks != 0 {
			t.Errorf("page %d still has %d marks", pg.Number, pg.Stats.Marks)
		}
	}
}

// pageReaderFunc adapts a function to the page reader interface.
type pageReaderFunc func([]byte) (domain.Page, error)

// ReadPage calls the function.
func (fn pageReaderFunc) ReadPage(data []byte) (domain.Page, error) { return fn(data) }

// TestStrictWaitsForEarlierPage pins that under the strict policy a failure on page 2 does not hide
// an earlier failure: the error comes from page 1 after the other worker has finished.
func TestStrictWaitsForEarlierPage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		it := domain.Item{ID: "doc", Files: []domain.File{{Name: "doc/first.rm"}, {Name: "doc/second.rm"}, {Name: "doc/last.rm"}}}
		reader := porttest.NewPages()
		fetch := func(_ context.Context, file domain.File) ([]byte, error) {
			switch file.Name {
			case "doc/first.rm":
				// Let the other worker finish page 2 before page 1 can fail.
				synctest.Wait()

				if got := reader.Count("ReadPage"); got != 1 {
					t.Errorf("parsed %d pages before page 1, want only page 2", got)
				}
			case "doc/last.rm":
				t.Error("fetched page 3 after an unreadable page")
			}

			return []byte("damaged"), nil
		}

		got, err := pages.ReadPages(t.Context(), reader, it, nil, fetch, 2, port.UnreadableStrict)
		if len(got) != 0 || !errors.Is(err, domain.ErrUnreadablePage) || err.Error() != "page 1 (first) does not parse" {
			t.Fatalf("strict read: %+v %v", got, err)
		}
	})
}

// TestReadPagesKeepsReadableContent pins that unreadable pages follow the chosen policy while
// readable ones keep their content, using a bad file, an old-version file and a good file.
func TestReadPagesKeepsReadableContent(t *testing.T) {
	t.Parallel()

	it := domain.Item{ID: "doc", Files: []domain.File{{Name: "doc/bad.rm"}, {Name: "doc/old.rm"}, {Name: "doc/good.rm"}}}
	parser := porttest.NewPages()
	reader := pageReaderFunc(func(data []byte) (domain.Page, error) {
		if string(data) == "old" {
			return domain.Page{}, domain.ErrPageVersion
		}

		return parser.ReadPage(data)
	})

	fetch := func(_ context.Context, file domain.File) ([]byte, error) {
		switch file.Name {
		case "doc/old.rm":
			return []byte("old"), nil
		case "doc/good.rm":
			return porttest.PageBytes(para("kept"), nil, 0), nil
		default:
			return []byte("damaged"), nil
		}
	}
	for _, policy := range []port.Unreadable{"", port.UnreadablePlaceholder, port.UnreadableBlank} {
		got, err := pages.ReadPages(t.Context(), reader, it, nil, fetch, 2, policy)
		if err != nil || len(got) != 3 || !slices.Equal(texts(got), []string{"kept"}) {
			t.Fatalf("%q: %+v, %v", policy, got, err)
		}

		for i, id := range []string{"bad", "old", "good"} {
			p := got[i]
			if p.ID != id || p.Number != i+1 || p.Missing || (p.Unreadable != nil) != (i < 2) {
				t.Fatalf("%q page %d: %+v", policy, i+1, p)
			}

			if e := p.Unreadable; e != nil && (e.ID != id || e.Number != i+1 || e.Unsupported != (i == 1)) {
				t.Fatalf("%q page %d: %+v", policy, i+1, e)
			}
		}
	}
}

// TestReadPagesRejectsUnknownPolicy pins that an unknown unreadable-page policy is refused with an
// error that names it.
func TestReadPagesRejectsUnknownPolicy(t *testing.T) {
	t.Parallel()

	f := newFixture(t, library3()...)
	if _, err := f.svc.Pages(t.Context(), "n1", nil, "typo"); err == nil || !strings.Contains(err.Error(), "typo") {
		t.Fatalf("unknown unreadable page policy: %v", err)
	}
}

// TestContainsCanonicalText pins that Contains matches paragraph and highlight text regardless of Unicode normalization form and case.
func TestContainsCanonicalText(t *testing.T) {
	t.Parallel()

	for stored, query := range map[string]string{"Café": "CAFE\u0301", "Cafe\u0301": "CAFÉ"} {
		for _, p := range []domain.Page{{Paragraphs: para("one " + stored)}, {Highlights: []domain.Highlight{{Text: stored, HasText: true}}}} {
			if !pages.Contains([]domain.Page{p}, query) {
				t.Errorf("%q missed %q", query, stored)
			}
		}
	}
}

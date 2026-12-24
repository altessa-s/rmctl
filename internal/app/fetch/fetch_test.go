// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package fetch_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/internal/app/fetch"
	"github.com/altessa-s/rmctl/internal/app/library"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
	"github.com/altessa-s/rmctl/internal/porttest"
)

// errBoom is the error the test doubles return when a test makes them fail.
var errBoom = errors.New("boom")

// setup builds a fetch service over an in-memory library of folders, documents, a trashed folder
// and a document with a path-escaping name, and returns it with its cloud and file system.
func setup(t testing.TB) (*fetch.Service, *porttest.Cloud, *porttest.MemFiles) {
	t.Helper()

	c := porttest.NewCloud()
	c.Add(
		porttest.Doc{ID: "f1aaaaaa", Name: "Books", Folder: true},
		porttest.Doc{ID: "f2aaaaaa", Name: "Sub/Dir", Folder: true, Parent: "f1aaaaaa"},
		porttest.Doc{ID: "d1aaaaaa", Name: "Paper", Parent: "f1aaaaaa", Ext: "pdf", Body: []byte("PDF ONE")},
		porttest.Doc{ID: "d2bbbbbb", Name: "paper", Parent: "f1aaaaaa", Ext: "pdf", Body: []byte("PDF TWO")},
		porttest.Doc{ID: "d3aaaaaa", Name: "Novel.epub", Parent: "f2aaaaaa", Ext: "epub", Body: []byte("EPUB")},
		porttest.Doc{ID: "d4aaaaaa", Name: "Notes", Parent: "f1aaaaaa"},
		porttest.Doc{ID: "d5aaaaaa", Name: "Old", Parent: "f1aaaaaa", Ext: "pdf", Trashed: true},
		porttest.Doc{ID: "d6aaaaaa", Name: "../escape", Ext: "pdf", Body: []byte("TOP")},
		porttest.Doc{ID: "f9aaaaaa", Name: "Bin", Folder: true, Trashed: true},
		porttest.Doc{ID: "d9aaaaaa", Name: "Binned", Parent: "f9aaaaaa", Ext: "pdf", Body: []byte("BIN")},
	)

	files := porttest.NewMemFiles()

	return fetch.New(library.New(c, c, c), c, files, porttest.NewArchiver(files), porttest.NewClock(porttest.Epoch)), c, files
}

// TestSafeName pins that SafeName replaces path separators, colons and control characters with "-"
// and turns empty or dot-only names into "unnamed".
func TestSafeName(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"Paper":     "Paper",
		"a/b":       "a-b",
		`a\b:c`:     "a-b-c",
		"tab\there": "tab-here",
		"del\x7f":   "del-",
		"":          "unnamed",
		".":         "unnamed",
		"..":        "unnamed",
		"  ":        "unnamed",
		"../x":      "..-x",
	} {
		if got := fetch.SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}

// FuzzSafeName pins that for any input SafeName returns one non-empty path component that is
// neither "." nor ".." and contains no separator.
func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"", ".", "..", "a/b", `..\..`, "x\x00y"} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		got := fetch.SafeName(s)
		if got == "" || got == "." || got == ".." || strings.ContainsAny(got, `/\:`) {
			t.Fatalf("SafeName(%q) = %q is not one safe component", s, got)
		}

		if filepath.Base(got) != got {
			t.Fatalf("SafeName(%q) = %q leaves its directory", s, got)
		}
	})
}

// TestFileNameAndDisambiguated pins that FileName appends the extension only when missing, and that
// Disambiguated inserts a short id taken from the item id before the extension.
func TestFileNameAndDisambiguated(t *testing.T) {
	t.Parallel()

	if got := fetch.FileName("Book.PDF", "pdf"); got != "Book.PDF" {
		t.Errorf("got %q", got)
	}

	if got := fetch.FileName("Book", "pdf"); got != "Book.pdf" {
		t.Errorf("got %q", got)
	}

	if got := fetch.FileName("Book", ""); got != "Book" {
		t.Errorf("got %q", got)
	}

	if got := fetch.Disambiguated("Book.pdf", "ab_cd-ef12345", "pdf"); got != "Book (abcd-ef1).pdf" {
		t.Errorf("got %q", got)
	}

	if got := fetch.Disambiguated("Folder", "12345678-9", ""); got != "Folder (12345678)" {
		t.Errorf("got %q", got)
	}
}

// TestGet pins that Get downloads the original to the right path, into a directory or under a given
// name, reports progress, refuses folders and notebooks, and leaves no file behind on failure.
func TestGet(t *testing.T) {
	t.Parallel()
	s, c, files := setup(t)

	path, err := s.Get(t.Context(), "/Books/Paper", "", nil)
	if err != nil || path != "Paper.pdf" {
		t.Fatalf("%v %q", err, path)
	}

	if b, _ := files.File("Paper.pdf"); string(b) != "PDF ONE" {
		t.Fatalf("got %q", b)
	}

	if err := files.MkdirAll("out"); err != nil {
		t.Fatal(err)
	}

	var done int64

	path, err = s.Get(t.Context(), "d3", "out", func(d, _ int64) { done = d })
	if err != nil || path != filepath.Join("out", "Novel.epub") || done != 4 {
		t.Fatalf("%v %q %d", err, path, done)
	}

	if path, err = s.Get(t.Context(), "d6", "x/", nil); err != nil || path != filepath.Join("x", "..-escape.pdf") {
		t.Fatalf("%v %q", err, path)
	}

	if path, err = s.Get(t.Context(), "d5", "named.pdf", nil); err != nil || path != "named.pdf" {
		t.Fatalf("trashed: %v %q", err, path)
	}

	for _, tc := range []struct {
		query string
		want  error
	}{
		{"/Books", domain.ErrNoOriginal},
		{"d4", domain.ErrNoOriginal},
		{"/Nope", domain.ErrNotFound},
		{"/", domain.ErrNotFound},
	} {
		if _, err := s.Get(t.Context(), tc.query, "", nil); !errors.Is(err, tc.want) {
			t.Errorf("%q: %v", tc.query, err)
		}
	}

	var amb *domain.AmbiguousError
	if _, err := s.Get(t.Context(), "d", "", nil); !errors.As(err, &amb) {
		t.Errorf("got %v", err)
	}

	c.Fail["Download"] = errBoom
	if _, err := s.Get(t.Context(), "d1", "again.pdf", nil); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}

	if _, ok := files.File("again.pdf"); ok {
		t.Fatal("a failed download left a file")
	}

	files.Fail["Stat"] = errBoom
	if _, err := s.Get(t.Context(), "d1", "x", nil); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}

	c.Fail["Root"] = errBoom
	if _, err := s.Get(t.Context(), "d1", "", nil); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

// TestMirror pins that Mirror writes the documents of a folder with disambiguated names, deletes a
// stale local file when asked, and skips everything on an incremental second run.
func TestMirror(t *testing.T) {
	t.Parallel()
	s, _, files := setup(t)
	files.Write(filepath.Join("m", "stale.pdf"), []byte("old"))

	report, err := s.Mirror(t.Context(), "/Books", "m", port.MirrorOptions{Delete: true, Jobs: 2})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		filepath.Join("m", "Paper (d1aaaaaa).pdf"),
		filepath.Join("m", "Sub-Dir", "Novel.epub"),
		filepath.Join("m", "paper (d2bbbbbb).pdf"),
	}
	if got := files.Paths(); !slices.Equal(got, want) {
		t.Fatalf("files %v", got)
	}

	if report != (port.MirrorReport{Written: 3, Skipped: 1, Deleted: 1}) {
		t.Fatalf("report %+v", report)
	}

	report, err = s.Mirror(t.Context(), "f1", "m", port.MirrorOptions{Incremental: true})
	if err != nil || report.Written != 0 || report.Skipped != 4 {
		t.Fatalf("%v %+v", err, report)
	}
}

// TestMirrorTopAndSingle pins that mirroring the whole library or a single document writes the
// expected files, sanitizing a name that would escape the directory.
func TestMirrorTopAndSingle(t *testing.T) {
	t.Parallel()
	s, _, files := setup(t)

	report, err := s.Mirror(t.Context(), "", "all", port.MirrorOptions{})
	if err != nil || report.Written != 4 {
		t.Fatalf("%v %+v", err, report)
	}

	if _, ok := files.File(filepath.Join("all", "..-escape.pdf")); !ok {
		t.Fatalf("files %v", files.Paths())
	}

	report, err = s.Mirror(t.Context(), "d3", "one", port.MirrorOptions{})
	if err != nil || report.Written != 1 {
		t.Fatalf("%v %+v", err, report)
	}

	report, err = s.Mirror(t.Context(), "d4", "none", port.MirrorOptions{})
	if err != nil || report.Skipped != 1 {
		t.Fatalf("%v %+v", err, report)
	}
}

// TestMirrorOfATrashedFolderDeletesNothing pins that mirroring a trashed folder or one of its
// documents returns ErrNotFound and, with Delete set, leaves local files untouched.
func TestMirrorOfATrashedFolderDeletesNothing(t *testing.T) {
	t.Parallel()
	s, _, files := setup(t)
	kept := filepath.Join("m", "mine.pdf")
	files.Write(kept, []byte("local"))

	for _, q := range []string{"f9aaaaaa", "d9aaaaaa"} {
		if _, err := s.Mirror(t.Context(), q, "m", port.MirrorOptions{Delete: true}); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: got %v", q, err)
		}
	}

	if got := files.Paths(); !slices.Equal(got, []string{kept}) {
		t.Fatalf("files %v", got)
	}
}

// TestMirrorFailures pins that a failure in the cloud or the file system during Mirror, or an
// unknown query, is returned as an error.
func TestMirrorFailures(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		cloud, local string
		opts         port.MirrorOptions
		query        string
	}{
		{cloud: "Root"},
		{cloud: "Download"},
		{local: "MkdirAll"},
		{local: "Stat", opts: port.MirrorOptions{Incremental: true}},
		{local: "Walk", opts: port.MirrorOptions{Delete: true}},
		{query: "/Nope"},
	} {
		s, c, files := setup(t)
		if tc.cloud != "" {
			c.Fail[tc.cloud] = errBoom
		}

		if tc.local != "" {
			files.Fail[tc.local] = errBoom
		}

		q := tc.query
		if q == "" {
			q = "/Books"
		}

		if _, err := s.Mirror(t.Context(), q, "m", tc.opts); err == nil {
			t.Errorf("%+v: no error", tc)
		}
	}

	s, _, files := setup(t)
	files.Write(filepath.Join("m", "stale"), nil)

	files.Fail["Remove"] = errBoom
	if _, err := s.Mirror(t.Context(), "/Books", "m", port.MirrorOptions{Delete: true}); !errors.Is(err, errBoom) {
		t.Fatalf("got %v", err)
	}
}

// TestNewPanics pins that fetch.New panics when any one of its five dependencies is nil.
func TestNewPanics(t *testing.T) {
	t.Parallel()

	c := porttest.NewCloud()
	lib := library.New(c, c, c)
	files := porttest.NewMemFiles()
	arc := porttest.NewArchiver(files)

	for i, f := range []func(){
		func() { fetch.New(nil, c, files, arc, porttest.NewClock(porttest.Epoch)) },
		func() { fetch.New(lib, nil, files, arc, porttest.NewClock(porttest.Epoch)) },
		func() { fetch.New(lib, c, nil, arc, porttest.NewClock(porttest.Epoch)) },
		func() { fetch.New(lib, c, files, nil, porttest.NewClock(porttest.Epoch)) },
		func() { fetch.New(lib, c, files, arc, nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("case %d did not panic", i)
				}
			}()

			f()
		}()
	}
}

// TestPlanReservesOriginalAndGeneratedNames pins that Plan never gives two files the same path,
// ignoring case, even when a generated disambiguated name equals another document's own name.
func TestPlanReservesOriginalAndGeneratedNames(t *testing.T) {
	t.Parallel()

	items := []domain.Item{
		{ID: "aaaaaaaa-1", Name: "Book"}, {ID: "aaaaaaaa-2", Name: "Book"},
		{ID: "other", Name: "Book (aaaaaaaa)"}, {ID: "third", Name: "Book (aaaaaaaa-2)"},
	}
	for i := range items {
		items[i].Files = []domain.File{{Name: string(items[i].ID) + ".pdf"}}
	}

	plan := fetch.Plan(domain.NewTree(1, items), domain.RootID, "out")
	seen := map[string]bool{}

	for _, file := range plan.Files {
		key := strings.ToLower(file.Path)
		if seen[key] {
			t.Errorf("repeated output %q", file.Path)
		}

		seen[key] = true
	}

	if len(seen) != len(items) {
		t.Errorf("%d unique paths for %d documents", len(seen), len(items))
	}
}

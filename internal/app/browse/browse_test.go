// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package browse_test

import (
	"errors"
	"testing"

	"github.com/altessa-s/rmctl/internal/app/browse"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
	"github.com/altessa-s/rmctl/internal/porttest"
)

// service returns a browse service over a double cloud holding a library of two folders, four
// documents, one trashed document and one trashed folder with a document inside, and the cloud
// itself.
func service(t testing.TB) (*browse.Service, *porttest.Cloud) {
	t.Helper()

	c := porttest.NewCloud()
	c.Add(
		porttest.Doc{ID: "f1aaaaaa", Name: "Books", Folder: true},
		porttest.Doc{ID: "f2aaaaaa", Name: "Fiction", Folder: true, Parent: "f1aaaaaa"},
		porttest.Doc{ID: "d1aaaaaa", Name: "Paper", Parent: "f1aaaaaa", Ext: "pdf", Tags: []string{"work", "draft"}, Pinned: true},
		porttest.Doc{ID: "d2aaaaaa", Name: "Novel", Parent: "f2aaaaaa", Ext: "epub", Tags: []string{"work"}},
		porttest.Doc{ID: "d3aaaaaa", Name: "Old", Ext: "pdf", Trashed: true},
		porttest.Doc{ID: "f3aaaaaa", Name: "Gone", Folder: true, Trashed: true},
		porttest.Doc{ID: "d4aaaaaa", Name: "Inside gone", Parent: "f3aaaaaa", Ext: "pdf"},
	)

	return newBrowse(c), c
}

// ids returns the identifiers of items, in order.
func ids(items []domain.Item) []domain.ItemID {
	out := make([]domain.ItemID, len(items))
	for i, it := range items {
		out[i] = it.ID
	}

	return out
}

// TestList pins that List resolves the empty query, a path, an ID prefix and a document, lists the
// trash only with all, and reports ErrNotFound for a missing path.
func TestList(t *testing.T) {
	t.Parallel()

	s, _ := service(t)
	for _, tc := range []struct {
		query string
		all   bool
		want  []domain.ItemID
		err   error
	}{
		{query: "", want: []domain.ItemID{"f1aaaaaa"}},
		{query: "/", all: true, want: []domain.ItemID{"f1aaaaaa", "f3aaaaaa", "d3aaaaaa"}},
		{query: "/Books", want: []domain.ItemID{"f2aaaaaa", "d1aaaaaa"}},
		{query: "f2", want: []domain.ItemID{"d2aaaaaa"}},
		{query: "/Books/Paper", want: []domain.ItemID{"d1aaaaaa"}},
		{query: "/Nope", err: domain.ErrNotFound},
		{query: "/Gone", all: true, want: []domain.ItemID{"d4aaaaaa"}},
	} {
		_, items, err := s.List(t.Context(), tc.query, tc.all)
		if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
			t.Errorf("%q: %v", tc.query, err)
			continue
		}

		if got := ids(items); len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
			t.Errorf("%q all=%v: %v, want %v", tc.query, tc.all, got, tc.want)
		}
	}
}

// TestStat pins that Stat finds an item by ID prefix and reports ErrNotFound for the root and a
// missing path and an AmbiguousError for a prefix shared by several items.
func TestStat(t *testing.T) {
	t.Parallel()

	s, _ := service(t)
	if _, it, err := s.Stat(t.Context(), "d3"); err != nil || it.Name != "Old" {
		t.Fatalf("%v %+v", err, it)
	}

	if _, _, err := s.Stat(t.Context(), "/"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("got %v", err)
	}

	if _, _, err := s.Stat(t.Context(), "/Missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("got %v", err)
	}

	var amb *domain.AmbiguousError
	if _, _, err := s.Stat(t.Context(), "d"); !errors.As(err, &amb) {
		t.Fatalf("got %v", err)
	}
}

// TestFind pins how Find combines its filters (name pattern, tags, starred, folder, trash) on the
// sample library and that a bad pattern or a document as the search folder is an error.
func TestFind(t *testing.T) {
	t.Parallel()

	s, _ := service(t)
	for _, tc := range []struct {
		name string
		q    port.FindQuery
		want int
		err  bool
	}{
		{name: "everything", q: port.FindQuery{}, want: 4},
		{name: "everything with trash", q: port.FindQuery{All: true}, want: 7},
		{name: "pattern", q: port.FindQuery{Pattern: "(?i)novel$"}, want: 1},
		{name: "tags all of", q: port.FindQuery{Tags: []string{"work", "draft"}}, want: 1},
		{name: "tag", q: port.FindQuery{Tags: []string{"work"}}, want: 2},
		{name: "starred", q: port.FindQuery{Starred: true}, want: 1},
		{name: "under", q: port.FindQuery{Under: "/Books/Fiction"}, want: 1},
		{name: "under a document", q: port.FindQuery{Under: "/Books/Paper"}, err: true},
		{name: "bad pattern", q: port.FindQuery{Pattern: "("}, err: true},
	} {
		_, items, err := s.Find(t.Context(), tc.q)
		if (err != nil) != tc.err || len(items) != tc.want {
			t.Errorf("%s: %v, %v", tc.name, err, ids(items))
		}
	}
}

// TestFailures pins that a failing root read surfaces its error from List, Stat and Find.
func TestFailures(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	s, c := service(t)

	c.Fail["Root"] = boom
	if _, _, err := s.List(t.Context(), "", false); !errors.Is(err, boom) {
		t.Fatalf("list %v", err)
	}

	if _, _, err := s.Stat(t.Context(), "x"); !errors.Is(err, boom) {
		t.Fatalf("stat %v", err)
	}

	if _, _, err := s.Find(t.Context(), port.FindQuery{}); !errors.Is(err, boom) {
		t.Fatalf("find %v", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()

	browse.New(nil, nil)
}

// FuzzList holds any query to three outcomes: a listing, a not-found, or a
// named failure of the library model. It never panics.
func FuzzList(f *testing.F) {
	for _, q := range []string{"", "/", "/Books", "f1", "d", "/Books/Paper/x", "//", "/../Books"} {
		f.Add(q)
	}

	s, _ := service(f)
	f.Fuzz(func(t *testing.T, q string) {
		_, _, err := s.List(t.Context(), q, true)

		var amb *domain.AmbiguousError
		if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrNotAFolder) && !errors.As(err, &amb) {
			t.Fatalf("%q: %v", q, err)
		}
	})
}

// TestCanonicalListAndFind pins that List and Find match names regardless of Unicode normalization form.
func TestCanonicalListAndFind(t *testing.T) {
	t.Parallel()

	for stored, query := range map[string]string{"Café": "Cafe\u0301", "Cafe\u0301": "Café"} {
		s, c := service(t)
		c.Add(porttest.Doc{ID: "d5aaaaaa", Name: stored})

		_, listed, err := s.List(t.Context(), "/"+query, false)
		if err != nil || len(listed) != 1 || listed[0].Name != stored {
			t.Fatalf("list: %v %v", listed, err)
		}

		_, found, err := s.Find(t.Context(), port.FindQuery{Pattern: "^/" + query + "$"})
		if err != nil || len(found) != 1 || found[0].Name != stored {
			t.Fatalf("find: %v %v", found, err)
		}
	}
}

// TestFindCombiningMarkQuantifier pins that a quantifier after a combining mark applies to the mark alone.
func TestFindCombiningMarkQuantifier(t *testing.T) {
	t.Parallel()
	s, c := service(t)
	c.Add(porttest.Doc{ID: "d5aaaaaa", Name: "Cafe"}, porttest.Doc{ID: "d6aaaaaa", Name: "Caf"})
	// Only the accent is optional.
	_, found, err := s.Find(t.Context(), port.FindQuery{Pattern: "^/Cafe\u0301?$"})
	if err != nil || len(found) != 1 || found[0].Name != "Cafe" {
		t.Fatalf("matches: %v %v", found, err)
	}
}

// TestFindStoredPath pins that Find matches the pattern against the stored, not the normalized, name.
func TestFindStoredPath(t *testing.T) {
	t.Parallel()
	s, c := service(t)

	const name = "Cafe\u0301"
	c.Add(porttest.Doc{ID: "d5aaaaaa", Name: name})

	_, found, err := s.Find(t.Context(), port.FindQuery{Pattern: `^/Cafe\p{M}$`})
	if err != nil || len(found) != 1 || found[0].Name != name {
		t.Fatalf("matches: %v %v", found, err)
	}
}

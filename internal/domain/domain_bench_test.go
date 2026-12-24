// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package domain_test

import (
	"fmt"
	"testing"

	"github.com/altessa-s/rmctl/internal/domain"
)

var (
	// sinkTree keeps a benchmarked tree alive so that the compiler cannot discard the call.
	sinkTree *domain.Tree
	// sinkItem keeps a benchmarked item alive so that the compiler cannot discard the call.
	sinkItem domain.Item
	// sinkItems keeps benchmarked items alive so that the compiler cannot discard the call.
	sinkItems []domain.Item
	// sinkBytes keeps benchmarked bytes alive so that the compiler cannot discard the call.
	sinkBytes []byte
	// sinkMeta keeps a benchmarked metadata value alive so that the compiler cannot discard the
	// call.
	sinkMeta domain.Metadata
)

// bigLibrary is n items: a folder for every hundred documents.
func bigLibrary(b *testing.B, n int) []domain.Item {
	b.Helper()

	items := make([]domain.Item, 0, n)
	for i := range n {
		if i%100 == 0 {
			items = append(items, item(b, fmt.Sprintf("folder-%05d", i), fmt.Sprintf("Folder %d", i), true, ""))
			continue
		}

		parent := fmt.Sprintf("folder-%05d", i-i%100)
		items = append(items, item(b, fmt.Sprintf("doc-%05d", i), fmt.Sprintf("Doc %d", i), false, parent,
			domain.File{Name: "x.pdf", Size: 100}))
	}

	return items
}

// BenchmarkNewTree measures building a tree from 1,000 and from 10,000 items.
func BenchmarkNewTree(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			items := bigLibrary(b, n)
			b.ReportAllocs()

			for b.Loop() {
				sinkTree = domain.NewTree(1, items)
			}
		})
	}
}

// BenchmarkResolve measures resolving a deep path, a full id and an id prefix in a tree of 10,000
// items.
func BenchmarkResolve(b *testing.B) {
	tr := domain.NewTree(1, bigLibrary(b, 10000))
	for _, q := range []string{"/Folder 9900/Doc 9999", "doc-09999", "folder-099"} {
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()

			for b.Loop() {
				it, _, err := tr.Resolve(q, false)
				if err != nil {
					b.Fatal(err)
				}

				sinkItem = it
			}
		})
	}
}

// BenchmarkChildren measures listing the children of one folder in a tree of 10,000 items.
func BenchmarkChildren(b *testing.B) {
	tr := domain.NewTree(1, bigLibrary(b, 10000))
	b.ReportAllocs()

	for b.Loop() {
		sinkItems = tr.Children("folder-05000", false)
	}
}

// BenchmarkMetadata measures parsing a document's metadata and the edits of it that are encoded
// back.
func BenchmarkMetadata(b *testing.B) {
	raw := domain.NewDocumentMetadata("A document with a name", "parent-id", at).Bytes()

	b.Run("parse", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))

		for b.Loop() {
			m, err := domain.ParseMetadata(raw)
			if err != nil {
				b.Fatal(err)
			}

			sinkMeta = m
		}
	})

	m, err := domain.ParseMetadata(raw)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("rename-encode", func(b *testing.B) {
		b.ReportAllocs()

		for b.Loop() {
			sinkBytes = m.Renamed("Another name", at).Bytes()
		}
	})
}

// BenchmarkRenamePageFiles measures one pass over the ink files of a PDF replacement.
func BenchmarkRenamePageFiles(b *testing.B) {
	const pages = 200

	renamed := make(map[string]string, pages)

	files := make([]domain.File, pages)
	for i := range pages {
		page := fmt.Sprintf("p-%04d", i)
		renamed[page] = "new-" + page
		files[i].Name = domain.PageFileName("doc", page)
	}

	b.ReportAllocs()

	for b.Loop() {
		for _, f := range files {
			if _, ok := domain.RenamedPageFile("doc", f, renamed); !ok {
				b.Fatal(f.Name)
			}
		}
	}
}

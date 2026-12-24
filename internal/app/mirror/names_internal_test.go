// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package mirror

import (
	"strings"
	"testing"

	"github.com/altessa-s/rmctl/internal/domain"
)

// TestMirrorKeepsEveryCollidingFolderAndDrawing pins that three folders with one name each get
// their own mapped directory and three documents with one name each get distinct drawing paths that
// map back to their ids.
func TestMirrorKeepsEveryCollidingFolderAndDrawing(t *testing.T) {
	t.Parallel()

	items := []domain.Item{
		{ID: "aaaaaaaa-1", Name: "Folder", Kind: domain.KindFolder},
		{ID: "aaaaaaaa-2", Name: "Folder", Kind: domain.KindFolder},
		{ID: "aaaaaaaa-3", Name: "Folder", Kind: domain.KindFolder},
	}

	snap := snapshotOf(domain.NewTree(1, items), domain.RootID)
	if len(snap.folders) != len(items)+1 {
		t.Errorf("folders mapped to %v", snap.folders)
	}

	r := run{e: &Engine{renders: true}, outputs: map[string]domain.ItemID{}}
	for _, it := range items {
		r.output(it.ID, "Book.epub", true)
	}

	if len(r.outputs) != len(items) {
		t.Fatalf("drawings mapped to %v", r.outputs)
	}

	for _, it := range items {
		out := r.output(it.ID, "Book.epub", false)
		if r.outputs[strings.ToLower(out)] != it.ID {
			t.Errorf("%s lost its drawing %s", it.ID, out)
		}
	}
}

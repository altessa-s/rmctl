// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package mirror

import (
	"errors"
	"testing"

	"github.com/altessa-s/rmctl/internal/porttest"
)

// TestOversizedJournal pins that readJournal refuses a journal file larger than maxJournal with
// ErrJournal.
func TestOversizedJournal(t *testing.T) {
	t.Parallel()

	files := porttest.NewMemFiles()
	files.Write(journalPath("dir"), []byte(`{"v":1}`))

	oversized := porttest.SizedFiles{LocalFiles: files, Size: maxJournal + 1}
	if _, err := readJournal(oversized, "dir"); !errors.Is(err, ErrJournal) {
		t.Fatalf("oversized journal accepted: %v", err)
	}
}

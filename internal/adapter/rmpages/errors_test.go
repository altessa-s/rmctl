//go:build cgo

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package rmpages

import (
	"testing"

	rmlines "github.com/altessa-s/rmlines-go"
)

// TestReadAllocationFailureIsFatal pins that an out-of-memory error from the parser is returned as
// is and not turned into a skippable page format error.
func TestReadAllocationFailureIsFatal(t *testing.T) {
	t.Parallel()
	// A resource failure must never be reported as a skippable page format.
	if err := readError(rmlines.ErrOutOfMemory); err != rmlines.ErrOutOfMemory {
		t.Fatalf("allocation failure became %v", err)
	}
}

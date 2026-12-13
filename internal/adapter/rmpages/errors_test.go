//go:build cgo

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package rmpages

import (
	"testing"

	rmlines "github.com/altessa-s/rmlines-go"
)

func TestReadAllocationFailureIsFatal(t *testing.T) {
	t.Parallel()
	// A resource failure must never be reported as a skippable page format.
	if err := readError(rmlines.ErrOutOfMemory); err != rmlines.ErrOutOfMemory {
		t.Fatalf("allocation failure became %v", err)
	}
}

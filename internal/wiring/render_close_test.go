//go:build (darwin || linux || windows) && cgo && !norender

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package wiring_test

import (
	"path/filepath"
	"testing"

	"github.com/altessa-s/rmctl/internal/port"
	"github.com/altessa-s/rmctl/internal/wiring"
)

// TestCloseReleasesRenderer pins that a render succeeds before Close and fails after it, because
// Close releases the renderer's native fonts.
func TestCloseReleasesRenderer(t *testing.T) {
	t.Parallel()

	svc, err := wiring.Build(options(t))
	if err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join("..", "adapter", "renderer", "testdata", "Notes.rmdoc")

	dest := filepath.Join(t.TempDir(), "notes.pdf")
	if _, err = svc.Rendering.RenderFile(t.Context(), archive, dest, port.RenderOptions{}); err != nil {
		t.Fatal(err)
	}

	if err = svc.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err = svc.Rendering.RenderFile(t.Context(), archive, dest, port.RenderOptions{}); err == nil {
		t.Fatal("profile's native fonts still usable after Close")
	}
}

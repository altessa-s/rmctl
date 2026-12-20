//go:build norender || !((darwin || linux || windows) && cgo)

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package renderer

import (
	"errors"
	"io"
	"testing"

	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
)

// TestStubAnswersUnsupported pins that the renderer stub reports
// domain.ErrRenderUnsupported, wrapping errNoRender, from both Available and Render.
func TestStubAnswersUnsupported(t *testing.T) {
	t.Parallel()

	r := New()
	if err := r.Available(); !errors.Is(err, domain.ErrRenderUnsupported) || !errors.Is(err, errNoRender) {
		t.Fatal(err)
	}

	if _, err := r.Render(t.Context(), nil, "", port.RenderOptions{}, io.Discard); !errors.Is(err, domain.ErrRenderUnsupported) || !errors.Is(err, errNoRender) {
		t.Fatal(err)
	}
}

//go:build norender || !((darwin || linux || windows) && cgo)

// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package renderer

import (
	"context"
	"io"

	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
)

// Renderer answers every call with errNoRender, a
// domain.ErrRenderUnsupported: rmrender-go draws on macOS, Linux and
// Windows, through cgo, and this build is none of them, has no cgo, or is
// rmctl-lite (the norender build tag), which leaves rmrender-go out on
// purpose.
type Renderer struct{}

var _ port.Renderer = (*Renderer)(nil)

// New returns the stub.
func New() *Renderer { return &Renderer{} }

// Close releases the renderer. The stub owns no resources.
func (*Renderer) Close() error { return nil }

// Available implements port.Renderer.
func (*Renderer) Available() error { return errNoRender }

// Render implements port.Renderer.
func (*Renderer) Render(context.Context, []byte, domain.ItemID, port.RenderOptions, io.Writer) (port.RenderReport, error) {
	return port.RenderReport{}, errNoRender
}

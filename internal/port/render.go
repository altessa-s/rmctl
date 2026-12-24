// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package port

import (
	"context"
	"fmt"
	"io"

	"github.com/altessa-s/rmctl/internal/domain"
)

// PDFMode is how a document becomes a PDF. The modes differ only for a
// document made from a PDF; a notebook comes out the same in each.
type PDFMode string

// The PDF modes.
const (
	// PDFFresh draws a new PDF: the imported pages as vectors, with their
	// links and outline, without forms, signatures or other annotations.
	PDFFresh PDFMode = "fresh"
	// PDFPreserving appends the marks to the imported PDF as an incremental
	// update, its own bytes untouched. A document whose pages were
	// reordered, added or hidden is refused.
	PDFPreserving PDFMode = "preserving"
	// PDFRecomposed writes a new PDF from the imported one's objects,
	// keeping forms and annotations; signatures stop verifying.
	PDFRecomposed PDFMode = "recomposed"
)

// PDFGrain is how a PDF draws grained ink: pencils, brushes and
// ballpoints. The grains differ only on Linux and Windows; macOS draws
// both the same.
type PDFGrain string

// The PDF grains.
const (
	// PDFGrainMask draws opaque ink's grain straight onto the page: about
	// half the bytes of PDFGrainGroup, with the edges macOS draws.
	PDFGrainMask PDFGrain = "mask"
	// PDFGrainGroup draws each grained stroke in a transparency group of
	// its own, as Linux and Windows did before: twice the bytes, and edges
	// most viewers draw lighter.
	PDFGrainGroup PDFGrain = "group"
)

// Unreadable is what a rendering does with an unreadable page: one whose .rm
// file is in the document but does not parse, because it is truncated,
// malformed or of a version this build does not read. A page without a .rm
// file is not one: the tablet writes none for a page nobody wrote on, and
// it is drawn as an empty page on its template.
type Unreadable string

// The ways of drawing an unreadable page.
const (
	// UnreadablePlaceholder draws "Rendering error" in the middle of the
	// page: on a plain sheet in a notebook, over the original page in a
	// document made from a PDF.
	UnreadablePlaceholder Unreadable = "placeholder"
	// UnreadableBlank draws the page as one nobody wrote on: an empty page
	// on its template, or the original page without marks.
	UnreadableBlank Unreadable = "blank"
	// UnreadableStrict fails the rendering, naming the page.
	UnreadableStrict Unreadable = "strict"
)

// Validate checks the policy for rendering or extraction. An empty policy
// uses the placeholder default.
func (u Unreadable) Validate() error {
	switch u {
	case "", UnreadablePlaceholder, UnreadableBlank, UnreadableStrict:
		return nil
	default:
		return fmt.Errorf("unknown unreadable page policy %q", u)
	}
}

// Format is what a rendering is drawn as: the whole document as a PDF, or
// one page as an image.
type Format string

// The formats.
const (
	FormatPDF Format = "pdf"
	// FormatPNG and FormatJPEG are a page as pixels, on white.
	FormatPNG  Format = "png"
	FormatJPEG Format = "jpg"
	// FormatSVG is a page as a standalone SVG document, without a
	// background.
	FormatSVG Format = "svg"
)

// Paper is the sheet a notebook page is laid out on; a page over an
// imported PDF keeps its PDF page's size.
type Paper string

// The papers.
const (
	PaperA4     Paper = "a4"
	PaperLetter Paper = "letter"
	// PaperTablet is the tablet's canvas at its own size.
	PaperTablet Paper = "tablet"
)

// RenderOptions shape a rendering.
type RenderOptions struct {
	// Page is the page drawn as an image, from 1; 0 draws the whole
	// document as a PDF.
	Page int
	// Format is what is drawn: FormatPDF for the whole document, an image
	// format for a page. Empty is FormatPDF without a page, FormatPNG with
	// one.
	Format Format
	// Mode is the PDF mode; empty is PDFFresh.
	Mode PDFMode
	// Grain is how a PDF draws grained ink; empty is PDFGrainMask.
	Grain PDFGrain
	// Paper is the sheet; empty is PaperA4.
	Paper Paper
	// Scale is a PNG's or a JPEG's pixels per .rm unit; 0 is the default,
	// at which a page is as wide as the tablet's screen.
	Scale float64
	// Quality is a JPEG's, from 1 to 100; 0 is the renderer's default.
	Quality int
	// NoTemplates draws the pages without their templates.
	NoTemplates bool
	// Unreadable is what an unreadable page becomes; empty is
	// UnreadablePlaceholder.
	Unreadable Unreadable
	// Document names the document of a local archive that holds several:
	// an identifier or a unique prefix of one.
	Document string
	// Progress reports pages processed, including pages omitted from the output.
	// Whole documents report their total before drawing, then each settled
	// page in order; reports may lag drawing by a pipeline window. Successful
	// rendering completes at that same total. Calls are synchronous: observers
	// must be quick and must not call back into the renderer.
	Progress Progress
	// DownloadProgress reports source bytes downloaded before drawing.
	DownloadProgress Progress
}

// RenderReport is what a rendering wrote, and what it could not keep.
type RenderReport struct {
	Path string
	// Pages is how many pages the file holds.
	Pages int
	// SkippedBlocks counts the blocks of pages that did not parse and were
	// left out; RefusedPages the pages naming a page the imported PDF does
	// not have; LinksDropped the links of an imported PDF a fresh PDF could
	// not carry over; UnreadablePages the pages that did not parse at all,
	// drawn as RenderOptions.Unreadable says.
	SkippedBlocks, RefusedPages, LinksDropped, UnreadablePages int
	// MissingPages counts listed pages drawn without a .rm file.
	MissingPages int
}

// Renderer draws documents packed as .rmdoc archives. A build without the
// native renderer answers every call with domain.ErrRenderUnsupported.
type Renderer interface {
	// Available reports domain.ErrRenderUnsupported in a build that draws
	// nothing, so a caller fails before downloading anything.
	Available() error
	// Render draws the document id of the archive (the first one when id
	// is empty), which the caller has found in it, into w: the page
	// opts.Page as the image opts.Format names, or the whole document as a
	// PDF, written as it is produced. Format, Mode, Grain, Paper, Scale and
	// Unreadable are set. A page beyond the document's is
	// domain.ErrNoSuchPage; an unreadable page under UnreadableStrict is
	// domain.ErrUnreadablePage. On failure w may have received part of the
	// drawing, which the caller discards.
	Render(ctx context.Context, archive []byte, id domain.ItemID, opts RenderOptions, w io.Writer) (RenderReport, error)
}

// RenderTreeOptions shape the drawing of every document below a folder.
type RenderTreeOptions struct {
	// All takes the documents in the trash too.
	All bool
	// Incremental skips a document whose PDF is there with the document's
	// modification time, and which the directory's manifest records drawn
	// from the same document with the same options; every PDF written takes
	// that time.
	Incremental bool
	// Jobs is how many documents are drawn at a time; 0 is the default.
	Jobs int
}

// RenderStatus is what became of one document of a folder drawn.
type RenderStatus string

// The statuses of a document of a folder drawn.
const (
	// RenderRendered means the PDF was written.
	RenderRendered RenderStatus = "rendered"
	// RenderUnchanged means an incremental drawing found the PDF there
	// with the document's modification time.
	RenderUnchanged RenderStatus = "unchanged"
	// RenderFailed means the document could not be drawn; nothing was
	// written for it.
	RenderFailed RenderStatus = "failed"
)

// RenderedDocument is one document of a folder drawn.
type RenderedDocument struct {
	Document domain.Item
	// LibraryPath is the document's path in the library.
	LibraryPath string
	Status      RenderStatus
	// Report is what was drawn; its Path is the PDF's, whatever the status.
	Report RenderReport
	// Err is why a document failed.
	Err error
}

// RenderTreeReport is what drawing a folder did: the directory written
// into and its documents, in library path order.
type RenderTreeReport struct {
	Dir       string
	Documents []RenderedDocument
}

// Count is how many documents have the status.
func (r RenderTreeReport) Count(status RenderStatus) int {
	n := 0

	for _, d := range r.Documents {
		if d.Status == status {
			n++
		}
	}

	return n
}

// Rendering draws documents to local files.
type Rendering interface {
	// Folder reports whether query names a folder ("" and "/" are the top
	// level), which RenderTree draws, rather than a document, which Render
	// draws. Items in the trash count.
	Folder(ctx context.Context, query string) (bool, error)
	// RenderTree draws every document below the folder query names as a
	// PDF under dir, keeping the folder tree, each file written whole or
	// not at all. opts draws a whole document: it names no page, image
	// format, scale or quality. An empty dir is a directory named after the
	// folder in the working directory. A document that fails is reported
	// and the others go on; the error then says how many failed.
	RenderTree(ctx context.Context, query, dir string, opts RenderOptions, tree RenderTreeOptions) (RenderTreeReport, error)
	// Render draws the document query names into dest, written whole or
	// not at all. An empty dest is a name made from the document's in the
	// working directory; a directory takes that name inside it.
	Render(ctx context.Context, query, dest string, opts RenderOptions) (RenderReport, error)
	// RenderFile draws a document of the local .rmdoc archive at path, as
	// Render does, without the cloud.
	RenderFile(ctx context.Context, path, dest string, opts RenderOptions) (RenderReport, error)
}

// Previews keeps the drawings "rmctl open" shows, so a document opened
// again unchanged with the same options is shown at once rather than drawn
// again.
type Previews interface {
	// Preview is the path of the drawing kept under key, a file named
	// name. When none is kept, draw produces it into a staging file, which
	// takes its place only once draw succeeds; drawn says it was drawn now.
	// key is a sha256 in hex of everything the drawing depends on.
	Preview(ctx context.Context, key, name string, draw func(w io.Writer) error) (path string, drawn bool, err error)
}

// Opener shows a file in the viewer the system picks for it. It returns
// once the viewer is asked to start, without waiting for it to close.
type Opener interface {
	Open(ctx context.Context, path string) error
}

// OpenReport is what "rmctl open" showed: the drawing, and whether it was
// drawn now or kept from an earlier open. A kept drawing reports its Path
// alone.
type OpenReport struct {
	RenderReport
	Drawn bool
}

// Viewing is the input port of "rmctl open": a document drawn as
// [Rendering] draws it, into the profile's previews, then shown in the
// system's viewer.
type Viewing interface {
	// Open draws the document query names, unless the previews keep its
	// drawing with opts from this very version of it, and shows the file.
	// A drawing that could not be shown still reports its path, with the
	// error.
	Open(ctx context.Context, query string, opts RenderOptions) (OpenReport, error)
	// OpenFile does the same for a document of the local .rmdoc archive at
	// path, without the cloud; the archive's size and modification time
	// stand for its version.
	OpenFile(ctx context.Context, path string, opts RenderOptions) (OpenReport, error)
}

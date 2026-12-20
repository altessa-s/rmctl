// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package write

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/altessa-s/rmctl/internal/app/library"
	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"
)

// pageIDs names the pages of a content upload, the same page the same way
// on every plan of it: a kept page by its old identifier, an appended one
// by the page of the PDF it shows. A replay after a conflict lays the pages
// out again and gives them the identifiers the plan announced.
type pageIDs struct {
	ids  port.IDs
	seen map[string]string
}

// name returns the page ID given to the page slot from.
func (p *pageIDs) name(from domain.PageSlot) string {
	key := "kept:" + from.ID
	if from.ID == "" {
		key = "pdf:" + strconv.Itoa(from.Original)
	}

	if id, ok := p.seen[key]; ok {
		return id
	}

	id := string(p.ids.NewID())
	p.seen[key] = id

	return id
}

// relaid is a document laid out for a new PDF: its pages before, the
// relayout, the .content it had, and the plan that describes them.
type relaid struct {
	before  []domain.PageSlot
	layout  domain.Relayout
	content []byte
	plan    port.ContentPlan
}

// putContent replaces the PDF of the PDF document name in parent with up,
// keeping its pages' annotations: see port.PutOptions.ContentOnly.
func (s *Service) putContent(ctx context.Context, tree *domain.Tree, parent domain.ItemID, name string, up upload,
	opts port.PutOptions, progress port.Progress,
) (domain.Item, error) {
	old, found, err := sameName(tree, parent, name)
	if err != nil {
		return domain.Item{}, err
	}

	if !found {
		return domain.Item{}, fmt.Errorf("%s: %w", name, domain.ErrNoContentTarget)
	}

	if old.Kind != domain.KindPDF && old.Kind != domain.KindAnnotatedPDF {
		return domain.Item{}, fmt.Errorf("%s is %s: %w", name, old.Kind, domain.ErrNotPDFDocument)
	}

	names := &pageIDs{ids: s.ids, seen: map[string]string{}}

	r, err := s.relay(ctx, old, up, names)
	if err != nil {
		return domain.Item{}, err
	}

	if opts.OnContentPlan != nil {
		opts.OnContentPlan(r.plan)
	}

	if err = checkRelay(up, r, opts); err != nil {
		return domain.Item{}, err
	}

	if opts.DryRun {
		would := old
		would.Size = up.size

		return would, nil
	}

	original, err := s.blobs.UploadFile(ctx, up.path, string(old.ID)+".pdf", progress)
	if err != nil {
		return domain.Item{}, fmt.Errorf("upload %s: %w", up.path, err)
	}

	var result domain.Item

	_, err = s.lib.Commit(ctx, func(ctx context.Context, tree *domain.Tree, state port.RootState) ([]domain.Record, error) {
		cur, ok := tree.Get(old.ID)
		switch {
		case !ok:
			return nil, domain.ErrVanished
		case tree.IsTrashed(cur.ID):
			return nil, domain.ErrInTrash
		case cur.Parent != old.Parent || cur.Name != old.Name:
			return nil, domain.ErrReplaceTargetChanged
		}
		// The pages are laid out again on a replay: the document may have
		// changed on the tablet meanwhile.
		again, rerr := s.relay(ctx, cur, up, names)
		if rerr == nil {
			rerr = checkRelay(up, again, opts)
		}

		if rerr != nil {
			return nil, rerr
		}

		rec, files, meta, ferr := s.relaidFiles(ctx, cur, original, up, again, opts.CurrentPage)
		if ferr != nil {
			return nil, ferr
		}

		result = domain.NewItem(rec, files, meta, cur.Tags)
		records, _ := library.Replace(state.Records, rec)

		return records, nil
	})
	if err != nil {
		return domain.Item{}, err
	}

	return result, nil
}

// relay lays doc's pages out for up, naming them with names, and describes
// the plan.
func (s *Service) relay(ctx context.Context, doc domain.Item, up upload, names *pageIDs) (relaid, error) {
	f, ok := doc.File("content")
	if !ok {
		return relaid{}, domain.MalformedFile("content", "missing from "+string(doc.ID))
	}

	content, err := s.lib.Read(ctx, f)
	if err != nil {
		return relaid{}, err
	}

	before, err := domain.ContentPages(content)
	if err != nil {
		return relaid{}, err
	}

	layout := domain.PlanRelayout(before, up.pages, names.name)
	plan := port.ContentPlan{
		Document: doc, OldPages: len(before), NewPages: len(layout.Kept) + len(layout.Appended),
		OldOriginal: domain.ContentOriginalPages(content), NewOriginal: up.pages,
		Kept: len(layout.Kept), Appended: len(layout.Appended), Dropped: len(layout.Dropped),
	}

	number := map[string]int{}
	for i, p := range before {
		number[p.ID] = i + 1
	}

	annotations := map[string]int{}

	for _, f := range doc.Files {
		if id, marked, _ := f.PageID(doc.ID); marked {
			annotations[id]++
		}
	}

	plan.IDMap = layout.Renamed()
	for _, p := range layout.Kept {
		if annotations[p.From] > 0 {
			plan.Annotated++
		}
	}

	for _, p := range layout.Dropped {
		if n := annotations[p.ID]; n > 0 {
			plan.Lost = append(plan.Lost, port.AnnotatedPage{Number: number[p.ID], ID: p.ID, Files: n})
		}
	}

	return relaid{before: before, layout: layout, content: content, plan: plan}, nil
}

// checkRelay refuses a relayout that drops annotations unless asked to, and
// an opening page beyond the document's new pages.
func checkRelay(up upload, r relaid, opts port.PutOptions) error {
	if len(r.plan.Lost) > 0 && !opts.DropAnnotations {
		pages := make([]string, len(r.plan.Lost))
		for i, p := range r.plan.Lost {
			pages[i] = fmt.Sprintf("page %d (%s, %d annotation files)", p.Number, p.ID, p.Files)
		}

		return fmt.Errorf("%w: %s", domain.ErrAnnotationsDropped, strings.Join(pages, ", "))
	}

	if opts.CurrentPage > r.plan.NewPages {
		return pageOutOfRange(up.path, opts.CurrentPage, r.plan.NewPages)
	}

	return nil
}

// relaidFiles uploads cur's new .content, .metadata and .pagedata and its
// index: the new original in place of the old, every file of a kept page
// as it was, the files of dropped pages and the thumbnails gone.
func (s *Service) relaidFiles(ctx context.Context, cur domain.Item, original domain.File, up upload, r relaid, current int) (
	domain.Record, []domain.File, domain.Metadata, error,
) {
	now := s.clock.Now()
	pages := r.layout.Pages()

	opening := ""
	if current > 0 {
		opening = pages[current-1].ID
	}

	content, err := domain.RelaidContent(r.content, r.layout, up.size, opening)
	if err != nil {
		return domain.Record{}, nil, domain.Metadata{}, err
	}

	meta, _, err := s.lib.Metadata(ctx, cur)
	if err != nil {
		return domain.Record{}, nil, domain.Metadata{}, err
	}

	meta = opened(meta.Rewritten(len(pages), now), current)

	var oldPagedata []byte
	if f, ok := cur.File("pagedata"); ok {
		if oldPagedata, err = s.lib.Read(ctx, f); err != nil {
			return domain.Record{}, nil, domain.Metadata{}, err
		}
	}

	id := string(cur.ID)

	rest, err := s.uploadAll(ctx, []named{
		{name: id + ".content", body: content},
		{name: id + ".metadata", body: meta.Bytes()},
		{name: id + ".pagedata", body: domain.RelaidPagedata(oldPagedata, r.before, r.layout)},
	})
	if err != nil {
		return domain.Record{}, nil, domain.Metadata{}, err
	}

	gone := map[string]bool{}
	for _, p := range r.layout.Dropped {
		gone[p.ID] = true
	}
	// A kept page's files are filed under its new identifier: the same
	// blobs, so nothing is uploaded again; only the index names them anew.
	renamed := r.layout.Renamed()
	files := []domain.File{original}

	for _, f := range cur.Files {
		page, _, owned := f.PageID(cur.ID)
		switch {
		case owned && gone[page], domain.IsThumbnail(cur.ID, f):
		case f.Name == id+".pdf", f.Name == id+".content", f.Name == id+".metadata", f.Name == id+".pagedata":
		default:
			f, _ = domain.RenamedPageFile(cur.ID, f, renamed)
			files = append(files, f)
		}
	}

	files = append(files, rest...)

	rec, err := s.docs.PutIndex(ctx, cur.ID, files)
	if err != nil {
		return domain.Record{}, nil, domain.Metadata{}, err
	}

	return rec, files, meta, nil
}

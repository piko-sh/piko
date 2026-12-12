// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package pdfwriter_domain

import (
	"context"
	"errors"
	"fmt"

	"piko.sh/piko/internal/layouter/layouter_domain"
)

// renderPageStreams paints all pages and returns their content streams.
//
// The boxes that start each page are collected in a single pass over the tree, so
// painting a page visits only that page's subtrees instead of walking the whole tree once
// per page.
//
// Takes rootBox (*layouter_domain.LayoutBox) which holds the root of the layout tree.
// Takes pageCount (int) which specifies the number of pages to render.
// Takes watermarkPrefix (string) which holds the watermark stream prefix prepended to
// each page.
//
// Returns []*ContentStream which holds the content streams for each page.
// Returns error when painting is cancelled before every page is painted.
func (painter *PdfPainter) renderPageStreams(
	ctx context.Context, rootBox *layouter_domain.LayoutBox, pageCount int, watermarkPrefix string,
) ([]*ContentStream, error) {
	entries := collectPageEntryBoxes(rootBox, pageCount)
	streams := make([]*ContentStream, pageCount)
	for i := range streams {
		if err := paintingCancellationCause(ctx); err != nil {
			return nil, fmt.Errorf("pdfwriter: painting cancelled at page %d: %w", i, err)
		}
		painter.basePageYOffset = float64(i) * painter.pageStride()
		painter.pageYOffset = painter.basePageYOffset
		streams[i] = painter.renderPageStream(ctx, entries[i], i, pageCount > 1, watermarkPrefix)
	}
	painter.pageYOffset = 0
	if err := paintingCancellationCause(ctx); err != nil {
		return nil, fmt.Errorf("pdfwriter: painting cancelled: %w", err)
	}
	return streams, nil
}

// paintPageBoxes recursively paints boxes belonging to the given page.
//
// Takes stream (*ContentStream) which holds the page content stream.
// Takes box (*layouter_domain.LayoutBox) which holds the box to paint.
// Takes pageIndex (int) which specifies the zero-based page index to paint.
func (painter *PdfPainter) paintPageBoxes(ctx context.Context, stream *ContentStream, box *layouter_domain.LayoutBox, pageIndex int) {
	if ctx.Err() != nil {
		return
	}
	if box.Type == layouter_domain.BoxNone {
		return
	}
	if coversPage(box, pageIndex) {
		painter.paintBoxToStream(ctx, stream, box, pageIndex)
		return
	}
	for _, child := range box.Children {
		painter.paintPageBoxes(ctx, stream, child, pageIndex)
	}
}

// coversPage reports whether a box is drawn on a page: the page it starts on, or any page
// a slice of it reaches when pagination split it.
//
// Takes box (*layouter_domain.LayoutBox) which is the box.
// Takes pageIndex (int) which is the page.
//
// Returns bool which is true when the box is drawn on the page.
func coversPage(box *layouter_domain.LayoutBox, pageIndex int) bool {
	if box.PageIndex == pageIndex {
		return true
	}
	for _, fragment := range box.Fragments {
		if fragment.PageIndex == pageIndex {
			return true
		}
	}
	return false
}

// stitchedForPage returns the geometry a split box's background and borders are drawn
// with on a page: the box as if unbroken, its slices laid end to end, placed so that this
// page's slice sits where pagination put it.
//
// Takes box (*layouter_domain.LayoutBox) which is the box.
// Takes pageIndex (int) which is the page being painted.
//
// Returns *layouter_domain.LayoutBox which is a shallow copy in effective coordinates, or
// nil for a box that is not split.
func stitchedForPage(box *layouter_domain.LayoutBox, pageIndex int) *layouter_domain.LayoutBox {
	if len(box.Fragments) == 0 {
		return nil
	}
	before, total := 0.0, 0.0
	var current *layouter_domain.BoxFragment
	for i := range box.Fragments {
		fragment := &box.Fragments[i]
		if fragment.PageIndex == pageIndex {
			current = fragment
			before = total
		}
		total += fragment.Bottom - fragment.Top
	}
	if current == nil {
		return nil
	}
	stitched := *box
	stitched.PageYOffset = 0
	stitched.ContentY = current.Top - before + box.Border.Top + box.Padding.Top
	stitched.ContentHeight = total - box.Border.Top - box.Padding.Top - box.Padding.Bottom - box.Border.Bottom
	return &stitched
}

// collectPageEntryBoxes returns each page's painting entry boxes in document order,
// excluding boxes inside a display:none subtree and boxes with an ancestor on the same
// page.
//
// Painting each entry with paintBoxToStream paints exactly what walking the whole tree
// from the root for that page would, because an entry's descendants on the page are
// painted within it.
//
// Takes root (*layouter_domain.LayoutBox) which is the root of the layout tree.
// Takes pageCount (int) which is the number of pages; boxes assigned to other pages are
// never painted.
//
// Returns [][]*layouter_domain.LayoutBox which holds the entry boxes for each page.
func collectPageEntryBoxes(root *layouter_domain.LayoutBox, pageCount int) [][]*layouter_domain.LayoutBox {
	entries := make([][]*layouter_domain.LayoutBox, pageCount)
	claimedByAncestor := make([]int, pageCount)
	appendPageEntryBoxes(root, entries, claimedByAncestor)
	return entries
}

// appendPageEntryBoxes walks a subtree, appending each box that starts a page to that
// page's entries. claimedByAncestor counts, per page, the boxes on the current path that
// are already entries, so their descendants on the same page are left to them.
//
// Takes box (*layouter_domain.LayoutBox) which is the subtree root to walk.
// Takes entries ([][]*layouter_domain.LayoutBox) which receives the entry boxes per page.
// Takes claimedByAncestor ([]int) which counts the ancestors on each page.
func appendPageEntryBoxes(box *layouter_domain.LayoutBox, entries [][]*layouter_domain.LayoutBox, claimedByAncestor []int) {
	if box == nil || box.Type == layouter_domain.BoxNone {
		return
	}
	if len(box.Fragments) > 0 {
		appendSplitPageEntryBoxes(box, entries, claimedByAncestor)
		return
	}

	page := box.PageIndex
	inRange := page >= 0 && page < len(entries)
	if inRange {
		if claimedByAncestor[page] == 0 {
			entries[page] = append(entries[page], box)
		}
		claimedByAncestor[page]++
	}
	for _, child := range box.Children {
		appendPageEntryBoxes(child, entries, claimedByAncestor)
	}
	if inRange {
		claimedByAncestor[page]--
	}
}

// appendSplitPageEntryBoxes records a split box on each covered page without a claiming
// ancestor and finds entries for its descendants.
//
// Takes box (*layouter_domain.LayoutBox) which is the split box to walk.
// Takes entries ([][]*layouter_domain.LayoutBox) which receives the entry boxes per page.
// Takes claimedByAncestor ([]int) which counts the ancestors on each page.
func appendSplitPageEntryBoxes(box *layouter_domain.LayoutBox, entries [][]*layouter_domain.LayoutBox, claimedByAncestor []int) {
	pages := coveredPages(box)
	for _, page := range pages {
		if page < 0 || page >= len(entries) {
			continue
		}
		if claimedByAncestor[page] == 0 {
			entries[page] = append(entries[page], box)
		}
		claimedByAncestor[page]++
	}
	for _, child := range box.Children {
		appendPageEntryBoxes(child, entries, claimedByAncestor)
	}
	for _, page := range pages {
		if page >= 0 && page < len(entries) {
			claimedByAncestor[page]--
		}
	}
}

// paintingCancellationCause reports cancellation during painting.
//
// A cause that already matches the context error yields the context error alone. A
// distinct cause is wrapped alongside the context error.
//
// Returns error which reports cancellation, or nil while painting can continue.
func paintingCancellationCause(ctx context.Context) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(cause, err) {
		return err
	}
	return fmt.Errorf("%w: %w", err, cause)
}

// coveredPages lists the pages a box is drawn on: the page it starts on and, for a box
// pagination split, every page a slice of it reaches.
//
// Takes box (*layouter_domain.LayoutBox) which is the box.
//
// Returns []int which holds the pages, the start page first.
func coveredPages(box *layouter_domain.LayoutBox) []int {
	pages := []int{box.PageIndex}
	for _, fragment := range box.Fragments {
		if fragment.PageIndex != box.PageIndex {
			pages = append(pages, fragment.PageIndex)
		}
	}
	return pages
}

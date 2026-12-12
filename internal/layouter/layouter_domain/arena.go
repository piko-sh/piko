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

package layouter_domain

import (
	"fmt"
	"sync"

	"piko.sh/piko/internal/mem"
	"piko.sh/stablepool"
)

const (
	// layoutArenaInitialBoxes is the box slab size a fresh arena starts with. A typical
	// document uses a few hundred boxes.
	layoutArenaInitialBoxes = 1024

	// layoutArenaInitialFragments is the fragment slab size a fresh arena starts with.
	layoutArenaInitialFragments = 1024

	// layoutArenaInitialStyles is the ComputedStyle slab size a fresh arena starts with. One
	// style is resolved for each element node.
	layoutArenaInitialStyles = 1024

	// layoutArenaPoolCapacity is the number of arenas created when the pool is first used.
	layoutArenaPoolCapacity = 4

	// layoutArenaPoolMax is the most arenas the pool keeps across garbage collections. Each
	// holds several megabytes of slabs, and documents are laid out far less often than pages
	// render, so a small set is enough; beyond it the pool's overflow hands out arenas the
	// garbage collector can free.
	layoutArenaPoolMax = 8

	// layoutArenaInitialBoxLists is the starting capacity of the LayoutBox pointer slab that
	// holds child lists.
	layoutArenaInitialBoxLists = 2048

	// layoutArenaInitialFragmentLists is the starting capacity of the Fragment pointer slab
	// that holds line and child fragment lists.
	layoutArenaInitialFragmentLists = 2048

	// layoutArenaInitialTextBytes is the starting capacity of the byte slab that holds
	// wrapped text segment strings.
	layoutArenaInitialTextBytes = 16384

	// layoutArenaRetainFactor sets the maximum retained slab capacity as a multiple of its
	// initial size.
	//
	// A larger slab is swapped for a fresh one of the starting size, so one very large
	// document cannot make a pooled arena hold its peak memory for the life of the process.
	layoutArenaRetainFactor = 4

	// bucketMinimumCapacity is the smallest bucket a growing append takes, so short lists do
	// not move through several tiny buckets.
	bucketMinimumCapacity = 8
)

// bucketSlab is a bump allocator for slice buckets of one element type.
//
// Buckets are cut from a shared slab with a full slice expression, so append never writes
// past a bucket's capacity into its neighbour. When the slab runs out it is replaced with
// a slab of double the size and the rest of the old slab is left unused. Buckets already
// handed out keep the old backing array alive.
type bucketSlab[T any] struct {
	// slab is the current backing array.
	slab []T

	// index is the bump index into slab.
	index int

	// initialSize is the slab length the arena started with. reset uses it to swap an
	// oversized slab for a fresh one.
	initialSize int
}

// LayoutArena is a pooled bump allocator for the LayoutBox, Fragment and ComputedStyle
// values of one document layout. These values all die together once the painter has used
// the LayoutResult, so the arena serves them from shared slabs and the whole arena is
// recycled at once.
//
// Get one with GetLayoutArena, pass it to the CSS resolver and BuildBoxTree, and release
// it with PutLayoutArena once the painter has finished. Nothing may keep boxes, fragments
// or styles after that point.
//
// One arena serves one layout call on one goroutine. The pool that hands out arenas is
// safe for concurrent documents.
type LayoutArena struct {
	// Link is the free-list pointer that stablepool's persistent mode needs. It must be the
	// first declared field.
	stablepool.Link

	// styles is the ComputedStyle slab.
	styles []ComputedStyle

	// boxes is the LayoutBox slab.
	boxes []LayoutBox

	// segmentScratch is the reusable buffer for wrapped text segments. Only one text run is
	// wrapped at a time in a document, so a single buffer is enough.
	segmentScratch []byte

	// fragments is the Fragment slab.
	fragments []Fragment

	// boxLists serves []*LayoutBox buckets (box children, table cell lists).
	boxLists bucketSlab[*LayoutBox]

	// fragmentLists serves []*Fragment buckets (line fragments and their children).
	fragmentLists bucketSlab[*Fragment]

	// textBytes serves the byte storage behind wrapped text segment strings.
	textBytes bucketSlab[byte]

	// styleIndex is the bump index into styles.
	styleIndex int

	// fragmentIndex is the bump index into fragments.
	fragmentIndex int

	// boxIndex is the bump index into boxes.
	boxIndex int

	// heapFallback marks an arena made outside the pool because the pool had reached its
	// growth limit. PutLayoutArena leaves these for the garbage collector instead of pooling
	// them, so a short burst cannot grow the pool's retained memory for good.
	heapFallback bool
}

var (
	// layoutArenaPool lazily builds the process-wide pool of layout arenas. Building it
	// lazily means programs that never lay out a document do not pay for the arenas.
	layoutArenaPool = sync.OnceValues(newLayoutArenaPool)
)

// alloc returns a zero-length bucket with exactly the requested capacity.
//
// Takes capacity (int) which is the bucket capacity in elements.
//
// Returns []T which is a length-zero slice whose capacity is capped at the bucket.
func (s *bucketSlab[T]) alloc(capacity int) []T {
	if s.index+capacity > len(s.slab) {
		size := max(len(s.slab)*2, capacity)
		s.slab = make([]T, size)
		s.index = 0
	}
	bucket := s.slab[s.index : s.index : s.index+capacity]
	s.index += capacity
	return bucket
}

// reset clears the used slab range, which releases any pointers held by the previous
// document, and rewinds the bump index. A slab that grew past the retain limit is
// replaced with a fresh one of the starting size.
func (s *bucketSlab[T]) reset() {
	s.slab = resetSlab(s.slab, s.index, s.initialSize)
	s.index = 0
}

// Reset clears the used slab ranges and rewinds the bump indices so the arena can serve
// the next document. Clearing releases any pointers the previous document's values held,
// so a pooled arena never keeps an old tree alive.
func (arena *LayoutArena) Reset() {
	arena.boxes = resetSlab(arena.boxes, arena.boxIndex, layoutArenaInitialBoxes)
	arena.fragments = resetSlab(arena.fragments, arena.fragmentIndex, layoutArenaInitialFragments)
	arena.styles = resetSlab(arena.styles, arena.styleIndex, layoutArenaInitialStyles)
	arena.boxIndex = 0
	arena.fragmentIndex = 0
	arena.styleIndex = 0
	arena.boxLists.reset()
	arena.fragmentLists.reset()
	arena.textBytes.reset()
	if cap(arena.segmentScratch) > layoutArenaInitialTextBytes*layoutArenaRetainFactor {
		arena.segmentScratch = nil
	}
	arena.segmentScratch = arena.segmentScratch[:0]
}

// NewStyle returns an arena-backed ComputedStyle set from the template.
//
// Style resolution stores one for each element node. Boxes copy the style by value, so
// the pointer only needs to live for the layout call, which is well within the arena
// lifetime.
//
// Takes template (*ComputedStyle) which holds the starting field values; it is copied.
//
// Returns *ComputedStyle which lives until the arena is released.
func (arena *LayoutArena) NewStyle(template *ComputedStyle) *ComputedStyle {
	if arena.styleIndex >= len(arena.styles) {
		arena.styles = growSlab(arena.styles, layoutArenaInitialStyles)
		arena.styleIndex = 0
	}
	style := &arena.styles[arena.styleIndex]
	arena.styleIndex++
	*style = *template
	return style
}

// newBox returns an arena-backed LayoutBox of the given type, style and parent, marked
// with the arena so descendant allocations can reach it.
//
// Takes boxType (BoxType) which is the kind of box.
// Takes style (*ComputedStyle) which is copied into the box.
// Takes parent (*LayoutBox) which is the box's parent, or nil for the root.
//
// Returns *LayoutBox which lives until the arena is released.
func (arena *LayoutArena) newBox(boxType BoxType, style *ComputedStyle, parent *LayoutBox) *LayoutBox {
	if arena.boxIndex >= len(arena.boxes) {
		arena.boxes = growSlab(arena.boxes, layoutArenaInitialBoxes)
		arena.boxIndex = 0
	}
	box := &arena.boxes[arena.boxIndex]
	arena.boxIndex++
	*box = LayoutBox{}
	box.Type = boxType
	box.Style = *style
	box.Parent = parent
	box.arena = arena
	return box
}

// newFragment returns an arena-backed Fragment set from the template.
//
// Takes template (*Fragment) which holds the starting field values; it is copied.
//
// Returns *Fragment which lives until the arena is released.
func (arena *LayoutArena) newFragment(template *Fragment) *Fragment {
	if arena.fragmentIndex >= len(arena.fragments) {
		arena.fragments = growSlab(arena.fragments, layoutArenaInitialFragments)
		arena.fragmentIndex = 0
	}
	fragment := &arena.fragments[arena.fragmentIndex]
	arena.fragmentIndex++
	*fragment = *template
	return fragment
}

// arenaOrNil returns the arena the box was allocated from, or nil for a nil or
// heap-allocated box.
//
// Returns *LayoutArena which is the box's arena, or nil.
func (b *LayoutBox) arenaOrNil() *LayoutArena {
	if b == nil {
		return nil
	}
	return b.arena
}

// newLayoutArenaPool builds the stablepool that backs GetLayoutArena.
//
// Returns *stablepool.Pool[LayoutArena] which is the new pool.
// Returns error when the pool settings are rejected.
func newLayoutArenaPool() (*stablepool.Pool[LayoutArena], error) {
	pool, err := stablepool.New[LayoutArena](
		initialiseLayoutArena,
		(*LayoutArena).Reset,
		layoutArenaPoolCapacity,
		stablepool.WithGrowth[LayoutArena](layoutArenaPoolMax),
		stablepool.WithOverflow[LayoutArena](),
	)
	if err != nil {
		return nil, fmt.Errorf("creating layout arena pool: %w", err)
	}
	return pool, nil
}

// initialiseLayoutArena is the stablepool set-up hook, run once for each arena.
//
// Takes arena (*LayoutArena) which is the arena to fill.
func initialiseLayoutArena(arena *LayoutArena) {
	arena.boxes = make([]LayoutBox, layoutArenaInitialBoxes)
	arena.fragments = make([]Fragment, layoutArenaInitialFragments)
	arena.styles = make([]ComputedStyle, layoutArenaInitialStyles)
	arena.boxLists = newBucketSlab[*LayoutBox](layoutArenaInitialBoxLists)
	arena.fragmentLists = newBucketSlab[*Fragment](layoutArenaInitialFragmentLists)
	arena.textBytes = newBucketSlab[byte](layoutArenaInitialTextBytes)
}

// newBucketSlab returns a bucket slab with a backing array of the given starting size.
//
// Takes initialSize (int) which is the starting slab length.
//
// Returns bucketSlab[T] which is ready to serve buckets.
func newBucketSlab[T any](initialSize int) bucketSlab[T] {
	var slab bucketSlab[T]
	slab.slab = make([]T, initialSize)
	slab.initialSize = initialSize
	return slab
}

// growSlab returns a slab of double the length (or initialSize when the slab is empty).
//
// Pointers already handed out stay valid because they point into the old backing array,
// which they keep alive. Callers reset their bump index to zero so the full new slab is
// used without wasting its first half.
//
// Takes slab ([]T) which is the full slab.
// Takes initialSize (int) which is the length to use when slab is empty.
//
// Returns []T which is the larger slab.
func growSlab[T any](slab []T, initialSize int) []T {
	return make([]T, max(len(slab)*2, initialSize))
}

// resetSlab clears the used part of slab so it no longer holds pointers from the last
// document. When the slab has grown past layoutArenaRetainFactor times initialSize, a
// fresh slab of initialSize is returned instead so the pooled arena gives back the extra
// memory.
//
// Takes slab ([]T) which is the slab to reset.
// Takes used (int) which is the number of entries handed out from slab.
// Takes initialSize (int) which is the slab's starting length.
//
// Returns []T which is the slab to use for the next document.
func resetSlab[T any](slab []T, used int, initialSize int) []T {
	if initialSize > 0 && len(slab) > initialSize*layoutArenaRetainFactor {
		return make([]T, initialSize)
	}
	clear(slab[:min(used, len(slab))])
	return slab
}

// appendInBucket appends value to slice, taking a bucket of double the capacity from the
// slab when the slice is full.
//
// The old contents are copied forward and the old bucket is left unused. The waste is
// bounded because the doubling keeps it under one extra copy of the final list.
//
// Takes s (*bucketSlab[T]) which is the slab to grow into.
// Takes slice ([]T) which is the list being built; it may be nil or heap-backed.
// Takes value (T) which is the element to append.
//
// Returns []T which is the grown list.
func appendInBucket[T any](s *bucketSlab[T], slice []T, value T) []T {
	if len(slice) < cap(slice) {
		return append(slice, value)
	}
	capacity := max(cap(slice)*2, bucketMinimumCapacity)
	grown := s.alloc(capacity)
	grown = append(grown, slice...)
	return append(grown, value)
}

// GetLayoutArena returns a ready arena from the pool.
//
// Pair each call with a PutLayoutArena once the layout result is no longer used, so the
// slabs are reused. The pool keeps at most layoutArenaPoolMax arenas; an arena that is
// never returned costs at most one kept slot, and arenas beyond the kept set come from
// the pool's overflow, which the garbage collector can free. When the pool could not be
// built, a throwaway arena that the pool does not track is returned instead.
//
// Returns *LayoutArena which is reset and ready for one document layout.
func GetLayoutArena() *LayoutArena {
	pool, err := layoutArenaPool()
	if err == nil {
		if arena := pool.Get(); arena != nil {
			return arena
		}
	}
	arena := new(LayoutArena)
	initialiseLayoutArena(arena)
	arena.heapFallback = true
	return arena
}

// PutLayoutArena resets an arena and returns it to the pool.
//
// nil is ignored. Throwaway arenas made when the pool could not be built are left for the
// garbage collector instead of being pooled.
//
// Takes arena (*LayoutArena) which is the arena to recycle.
func PutLayoutArena(arena *LayoutArena) {
	if arena == nil || arena.heapFallback {
		return
	}
	pool, err := layoutArenaPool()
	if err != nil {
		return
	}
	pool.Put(arena)
}

// newLayoutBoxIn allocates a LayoutBox from the arena, or from the heap when arena is nil
// so unit tests and callers without an arena keep working.
//
// Takes arena (*LayoutArena) which is the arena to allocate from, or nil.
// Takes boxType (BoxType) which is the kind of box.
// Takes style (*ComputedStyle) which is copied into the box.
// Takes parent (*LayoutBox) which is the box's parent, or nil for the root.
//
// Returns *LayoutBox which is the new box.
func newLayoutBoxIn(arena *LayoutArena, boxType BoxType, style *ComputedStyle, parent *LayoutBox) *LayoutBox {
	if arena == nil {
		return newLayoutBox(boxType, style, parent)
	}
	return arena.newBox(boxType, style, parent)
}

// newFragmentIn allocates a Fragment from the arena, or from the heap when arena is nil.
//
// Takes arena (*LayoutArena) which is the arena to allocate from, or nil.
// Takes template (Fragment) which holds the starting field values.
//
// Returns *Fragment which is set from the template.
func newFragmentIn(arena *LayoutArena, template Fragment) *Fragment {
	if arena == nil {
		return new(template)
	}
	return arena.newFragment(&template)
}

// appendBoxIn appends box to slice using the arena's box list slab, or with a plain
// append when arena is nil.
//
// Takes arena (*LayoutArena) which is the arena to allocate from, or nil.
// Takes slice ([]*LayoutBox) which is the list being built.
// Takes box (*LayoutBox) which is the element to append.
//
// Returns []*LayoutBox which is the grown list.
func appendBoxIn(arena *LayoutArena, slice []*LayoutBox, box *LayoutBox) []*LayoutBox {
	if arena == nil {
		return append(slice, box)
	}
	return appendInBucket(&arena.boxLists, slice, box)
}

// newFragmentSliceIn returns a zero-length []*Fragment with the given capacity from the
// arena's fragment list slab, or from the heap when arena is nil.
//
// Takes arena (*LayoutArena) which is the arena to allocate from, or nil.
// Takes capacity (int) which is the exact capacity needed.
//
// Returns []*Fragment which is a length-zero slice ready for append.
func newFragmentSliceIn(arena *LayoutArena, capacity int) []*Fragment {
	if arena == nil {
		return make([]*Fragment, 0, capacity)
	}
	return arena.fragmentLists.alloc(capacity)
}

// arenaStringIn copies text into the arena's byte slab and returns a zero-copy string
// over the copy, or an ordinary string when arena is nil. The returned string shares the
// arena lifetime: it is valid until the arena is released, the same rule as arena boxes
// and fragments.
//
// Takes arena (*LayoutArena) which is the arena to allocate from, or nil.
// Takes text ([]byte) which is the bytes to copy.
//
// Returns string which is the stable copy of text.
func arenaStringIn(arena *LayoutArena, text []byte) string {
	if len(text) == 0 {
		return ""
	}
	if arena == nil {
		return string(text)
	}
	bucket := arena.textBytes.alloc(len(text))
	bucket = append(bucket, text...)
	return mem.String(bucket)
}

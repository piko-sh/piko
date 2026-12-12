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

package ast_domain

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/stablepool"
)

const (
	// initialNodeCount is the initial capacity for template nodes in a render arena. A new
	// arena starts small and grows to the pages it renders; the pool keeps the grown slab
	// while it fits the arena's share of the retained-memory budget.
	initialNodeCount = 512

	// initialDirectWriters is the initial capacity for the direct writers slice. It starts
	// small and grows with the pages rendered, like initialNodeCount.
	initialDirectWriters = 512

	// initialByteBufs is the initial capacity for the byte buffer slice.
	initialByteBufs = 512

	// initialAnnotations is the starting capacity for the annotations slice.
	initialAnnotations = 32

	// defaultByteBufCap is the default capacity in bytes for byte buffers.
	defaultByteBufCap = 512

	// maxNodeCount is the upper limit for the node slice before it is shrunk back to its
	// initial size, which protects against memory bloat from very large or hostile pages.
	// The limit is set high to avoid shrinking and regrowing the slab on heavy pages.
	maxNodeCount = initialNodeCount * 64

	// maxDirectWriters is the upper limit for direct writer slice capacity before it is
	// shrunk. See maxNodeCount for the reasoning.
	maxDirectWriters = initialDirectWriters * 64

	// maxByteBufs is the maximum number of byte buffers before the slice is reset. See
	// maxNodeCount for the reasoning.
	maxByteBufs = initialByteBufs * 64

	// maxAnnotations is the limit at which the annotations slice is reallocated. See
	// maxNodeCount for the reasoning.
	maxAnnotations = initialAnnotations * 64

	// maxBucketMultiplier is the growth threshold for slab reallocation.
	//
	// When a bucket grows past this multiple of its initial size, it is reset. See
	// maxNodeCount for the reasoning.
	maxBucketMultiplier = 64

	// maxByteBufCapacity is the maximum capacity in bytes before a buffer is reset.
	maxByteBufCapacity = 64 * 1024

	// arenasKeptPerProcessor sets how many arenas the pool keeps for each processor.
	//
	// Two cover a render plus another active request, such as a partial request.
	arenasKeptPerProcessor = 2

	// DefaultArenaRetainedBytes is the default memory budget for the arenas the pool keeps
	// across garbage collections. Arenas beyond it come from the overflow, which the garbage
	// collector can free.
	DefaultArenaRetainedBytes int64 = 64 << 20
)

var (
	// arenaRetainedBytes is the memory budget for the arenas the pool keeps across garbage
	// collections. A budget below one arena turns pooling off.
	arenaRetainedBytes atomic.Int64

	// arenaSlabShare is the bytes of node and writer slabs one kept arena may hold after a
	// reset: the budget divided by the arenas the pool keeps. A larger slab is shrunk back.
	arenaSlabShare atomic.Int64

	// arenaPoolMutex serialises building the pool on first use.
	arenaPoolMutex sync.Mutex

	// arenaPoolBuildFailed records that building the pool failed for the current budget, so
	// later GetArena calls fall back to unpooled arenas without retrying under the mutex or
	// logging again. Changing the budget or resetting the pool clears it.
	arenaPoolBuildFailed atomic.Bool

	// childBucketCaps defines the available bucket capacities for child slices.
	childBucketCaps = [13]int{2, 4, 6, 8, 10, 12, 16, 24, 32, 48, 64, 96, 128}

	// attributeBucketCapacities defines the bucket capacities for attribute slices.
	attributeBucketCapacities = [7]int{2, 4, 6, 8, 10, 12, 16}

	// attributeWriterBucketCapacities defines the slice bucket capacities for the attribute
	// writer, using sizes 2, 4, 8, 10, 12, and 16.
	attributeWriterBucketCapacities = [6]int{2, 4, 8, 10, 12, 16}

	// rootNodesBucketCaps defines the bucket capacities for root nodes slices. Values are:
	// 1, 2, 4, 6, 8, 10, 12, 16, 24, 32, 48, 64, 96, 128.
	rootNodesBucketCaps = [14]int{1, 2, 4, 6, 8, 10, 12, 16, 24, 32, 48, 64, 96, 128}

	// initialChildCounts holds the initial bucket counts for high-water mark comparisons
	// during Reset. These values match those used in initialiseArena.
	initialChildCounts = [13]int{128, 96, 64, 48, 32, 32, 16, 16, 8, 8, 4, 4, 4}

	// initialAttrCounts holds the initial bucket counts for attribute slab allocation.
	initialAttrCounts = [7]int{192, 128, 64, 32, 16, 16, 8}

	// initialWriterCounts holds the initial bucket counts for attribute writer slab
	// allocation.
	initialWriterCounts = [6]int{128, 64, 32, 16, 16, 8}

	// initialRootNodesCounts holds the initial bucket counts for root node slab allocation.
	initialRootNodesCounts = [14]int{8, 8, 8, 4, 4, 4, 4, 4, 2, 2, 2, 2, 2, 2}

	// arenaPool holds the active stablepool for arena instances. Wrapped in atomic.Pointer
	// so ResetArenaPool can swap in a fresh pool without racing concurrent Get/Put callers.
	arenaPool atomic.Pointer[stablepool.Pool[RenderArena]]

	// templateNodeSize is the byte size of one TemplateNode in an arena slab.
	templateNodeSize = int64(reflect.TypeFor[TemplateNode]().Size())

	// directWriterSize is the byte size of one DirectWriter in an arena slab.
	directWriterSize = int64(reflect.TypeFor[DirectWriter]().Size())

	// runtimeAnnotationSize is the byte size of one RuntimeAnnotation in an arena slab.
	runtimeAnnotationSize = int64(reflect.TypeFor[RuntimeAnnotation]().Size())

	// nodePointerSize is the byte size of one *TemplateNode slot in a child or root slab.
	nodePointerSize = int64(reflect.TypeFor[*TemplateNode]().Size())

	// htmlAttributeSize is the byte size of one HTMLAttribute slot in an attribute slab.
	htmlAttributeSize = int64(reflect.TypeFor[HTMLAttribute]().Size())

	// writerPointerSize is the byte size of one *DirectWriter slot in a writer slab.
	writerPointerSize = int64(reflect.TypeFor[*DirectWriter]().Size())
)

func init() {
	setArenaBudget(DefaultArenaRetainedBytes)
}

// slabBucket holds pre-allocated backing arrays for slices of a specific capacity.
type slabBucket[T any] struct {
	// backing holds pre-allocated slices for reuse.
	backing []T

	// used tracks the number of allocated slices in this bucket.
	used int

	// cap is the initial capacity for slices in this bucket.
	cap int
}

// RenderArena is a pooled container holding pre-allocated slabs for all AST types used
// during a single render request. The entire arena is obtained and released as a single
// unit, rather than managing each allocation separately.
type RenderArena struct {
	// Link is the free-list link that stablepool's persistent mode needs to keep the arena
	// in its pool. It must be the first field.
	stablepool.Link

	// byteBufs holds byte buffers for DirectWriter operations.
	byteBufs [][]byte

	// nodes is a contiguous slab of TemplateNode values for arena allocation.
	nodes []TemplateNode

	// directWriters is a slab of DirectWriter instances for reuse.
	directWriters []DirectWriter

	// annotations is a slab of RuntimeAnnotation values for reuse.
	annotations []RuntimeAnnotation

	// rootNodesSlabs holds pre-allocated slices of template node pointers, organised by
	// capacity bucket for efficient reuse.
	rootNodesSlabs [len(rootNodesBucketCaps)]slabBucket[[]*TemplateNode]

	// childSlabs holds the child slice slabs organised by capacity bucket. Buckets: 2, 4, 6,
	// 8, 10, 12, 16, 24, 32, 48, 64, 96, 128.
	childSlabs [len(childBucketCaps)]slabBucket[[]*TemplateNode]

	// attributeSlabs holds attribute slice storage organised by capacity bucket. Buckets
	// have capacities: 2, 4, 6, 8, 10, 12, 16.
	attributeSlabs [len(attributeBucketCapacities)]slabBucket[[]HTMLAttribute]

	// attributeWriterSlabs holds buckets for attribute writer slices, sized at capacities 2,
	// 4, 8, 10, 12, and 16.
	attributeWriterSlabs [len(attributeWriterBucketCapacities)]slabBucket[[]*DirectWriter]

	// ast holds the reusable TemplateAST; typically one per render.
	ast TemplateAST

	// byteBufferIndex is the next available index in byteBufs; reset to 0 on arena reset.
	byteBufferIndex int

	// directWriterIndex is the next available index in the directWriters slab.
	directWriterIndex int

	// annotationIndex is the next available index in the annotations slab.
	annotationIndex int

	// nodeIndex is the next available index in the nodes slice.
	nodeIndex int

	// astUsed tracks whether the arena's AST has been allocated.
	astUsed bool

	// heapFallback marks an arena made outside the pool because the pool was full or could
	// not be built. PutArena leaves these for the garbage collector instead of pooling them,
	// so a short burst of traffic cannot raise the memory the pool keeps.
	heapFallback bool
}

// GetNode returns a zeroed TemplateNode from the arena's slab.
//
// Returns *TemplateNode which is a pooled node ready for use.
func (a *RenderArena) GetNode() *TemplateNode {
	if a.nodeIndex >= len(a.nodes) {
		a.growNodes()
	}
	node := &a.nodes[a.nodeIndex]
	a.nodeIndex++
	node.IsPooled = true
	return node
}

// GetChildSlice returns a child slice of at least the requested capacity.
//
// Takes capacity (int) which specifies the minimum slice capacity required.
//
// Returns *[]*TemplateNode which is a pointer to the backing slice for API compatibility,
// or nil if capacity exceeds the maximum bucket size.
// Returns []*TemplateNode which is the slice ready for use, or nil if capacity is zero or
// negative.
func (a *RenderArena) GetChildSlice(capacity int) (*[]*TemplateNode, []*TemplateNode) {
	if capacity <= 0 {
		return nil, nil
	}

	bucketIndex := a.childBucketIndex(capacity)
	if bucketIndex < 0 {
		s := make([]*TemplateNode, 0, capacity)
		return nil, s
	}

	return getSliceFromBucket(&a.childSlabs[bucketIndex], a.growChildBucket, bucketIndex, func(s *[]*TemplateNode) { *s = (*s)[:0] })
}

// GetAttrSlice returns an attribute slice of at least the requested capacity.
//
// Takes capacity (int) which specifies the minimum slice capacity needed.
//
// Returns *[]HTMLAttribute which is the backing slice pointer for reuse, or nil if
// capacity is zero or negative, or if the capacity exceeds bucket sizes.
// Returns []HTMLAttribute which is the slice ready for use, or nil if capacity is zero or
// negative.
func (a *RenderArena) GetAttrSlice(capacity int) (*[]HTMLAttribute, []HTMLAttribute) {
	if capacity <= 0 {
		return nil, nil
	}

	bucketIndex := a.attributeBucketIndex(capacity)
	if bucketIndex < 0 {
		s := make([]HTMLAttribute, 0, capacity)
		return nil, s
	}

	return getSliceFromBucket(&a.attributeSlabs[bucketIndex], a.growAttrBucket, bucketIndex, func(s *[]HTMLAttribute) { *s = (*s)[:0] })
}

// GetAttrWriterSlice returns an attribute writer slice of at least the requested
// capacity.
//
// Takes capacity (int) which specifies the minimum size of the slice.
//
// Returns *[]*DirectWriter which is the backing array pointer for reuse, or nil if the
// slice cannot be pooled.
// Returns []*DirectWriter which is the slice ready for use.
func (a *RenderArena) GetAttrWriterSlice(capacity int) (*[]*DirectWriter, []*DirectWriter) {
	if capacity <= 0 {
		return nil, nil
	}

	bucketIndex := a.attributeWriterBucketIndex(capacity)
	if bucketIndex < 0 {
		s := make([]*DirectWriter, 0, capacity)
		return nil, s
	}

	return getSliceFromBucket(&a.attributeWriterSlabs[bucketIndex], a.growAttrWriterBucket, bucketIndex, func(s *[]*DirectWriter) { *s = (*s)[:0] })
}

// GetDirectWriter returns a zeroed DirectWriter from the slab.
//
// Returns *DirectWriter which is ready for use.
func (a *RenderArena) GetDirectWriter() *DirectWriter {
	if a.directWriterIndex >= len(a.directWriters) {
		a.growDirectWriters()
	}
	dw := &a.directWriters[a.directWriterIndex]
	a.directWriterIndex++
	return dw
}

// GetByteBuf returns a byte buffer from the arena.
//
// Returns *[]byte which is a reset buffer ready for use.
func (a *RenderArena) GetByteBuf() *[]byte {
	if a.byteBufferIndex >= len(a.byteBufs) {
		a.growByteBufs()
	}
	buffer := &a.byteBufs[a.byteBufferIndex]
	*buffer = (*buffer)[:0]
	a.byteBufferIndex++
	return buffer
}

// GetRuntimeAnnotation returns a RuntimeAnnotation from the slab.
//
// Returns *RuntimeAnnotation which is the next available annotation from the arena,
// growing the pool if needed.
func (a *RenderArena) GetRuntimeAnnotation() *RuntimeAnnotation {
	if a.annotationIndex >= len(a.annotations) {
		a.growAnnotations()
	}
	ra := &a.annotations[a.annotationIndex]
	a.annotationIndex++
	return ra
}

// GetTemplateAST returns the arena's single TemplateAST.
//
// Returns *TemplateAST which is the pooled template AST for this arena.
func (a *RenderArena) GetTemplateAST() *TemplateAST {
	if a.astUsed {
		return GetTemplateAST()
	}
	a.astUsed = true
	a.ast.isPooled = true
	return &a.ast
}

// GetRootNodesSlice returns a root nodes slice of at least the requested capacity.
//
// Takes capacity (int) which specifies the minimum slice capacity needed.
//
// Returns []*TemplateNode which is a slice with the requested capacity, or nil if
// capacity is zero or negative.
func (a *RenderArena) GetRootNodesSlice(capacity int) []*TemplateNode {
	if capacity <= 0 {
		return nil
	}

	bucketIndex := a.rootNodesBucketIndex(capacity)
	if bucketIndex < 0 {
		return make([]*TemplateNode, 0, capacity)
	}

	bucket := &a.rootNodesSlabs[bucketIndex]
	if bucket.used >= len(bucket.backing) {
		a.growRootNodesBucket(bucketIndex)
	}

	backing := bucket.backing[bucket.used]
	bucket.used++
	return backing[:0]
}

// Reset clears all indices and resets used objects, preparing the arena for reuse. This
// is run by the pool when PutArena returns the arena.
//
// For DoS protection, slabs that have grown beyond high-water mark limits are shrunk back
// to initial size. This prevents memory bloat from malicious or pathological requests
// while allowing legitimate growth to be retained.
func (a *RenderArena) Reset() {
	a.resetNodes()
	a.resetChildSlabs()
	a.resetAttrSlabs()
	a.resetAttrWriterSlabs()
	a.resetDirectWriters()
	a.resetByteBufs()
	a.resetAnnotations()
	a.resetAST()
	a.resetRootNodesSlabs()
	a.shrinkToShare()
}

// growNodes doubles the capacity of the node slice.
func (a *RenderArena) growNodes() {
	newSize := len(a.nodes) * 2
	newNodes := make([]TemplateNode, newSize)
	copy(newNodes, a.nodes)
	a.nodes = newNodes
}

//revive:disable:add-constant

// childBucketIndex returns the bucket index for the given capacity.
//
// Takes capacity (int) which is the required slice capacity.
//
// Returns int which is the bucket index, or -1 if the capacity exceeds 128.
func (*RenderArena) childBucketIndex(capacity int) int {
	switch {
	case capacity <= 2:
		return 0
	case capacity <= 4:
		return 1
	case capacity <= 6:
		return 2
	case capacity <= 8:
		return 3
	case capacity <= 10:
		return 4
	case capacity <= 12:
		return 5
	case capacity <= 16:
		return 6
	case capacity <= 24:
		return 7
	case capacity <= 32:
		return 8
	case capacity <= 48:
		return 9
	case capacity <= 64:
		return 10
	case capacity <= 96:
		return 11
	case capacity <= 128:
		return 12
	default:
		return -1
	}
}

// growChildBucket doubles the capacity of the child bucket at the given index.
//
// Takes index (int) which specifies the bucket index to grow.
func (a *RenderArena) growChildBucket(index int) {
	growSlabBucket(&a.childSlabs[index], func(c int) []*TemplateNode { return make([]*TemplateNode, 0, c) })
}

// attributeBucketIndex returns the bucket index for a given attribute capacity.
//
// Takes capacity (int) which is the number of attributes to store.
//
// Returns int which is the bucket index, or -1 if capacity exceeds 16.
func (*RenderArena) attributeBucketIndex(capacity int) int {
	switch {
	case capacity <= 2:
		return 0
	case capacity <= 4:
		return 1
	case capacity <= 6:
		return 2
	case capacity <= 8:
		return 3
	case capacity <= 10:
		return 4
	case capacity <= 12:
		return 5
	case capacity <= 16:
		return 6
	default:
		return -1
	}
}

// growAttrBucket doubles the capacity of the attribute slab at the given index.
//
// Takes index (int) which specifies the attribute bucket to grow.
func (a *RenderArena) growAttrBucket(index int) {
	growSlabBucket(&a.attributeSlabs[index], func(c int) []HTMLAttribute { return make([]HTMLAttribute, 0, c) })
}

// attributeWriterBucketIndex returns the bucket index for the given capacity.
//
// Takes capacity (int) which specifies the required writer capacity.
//
// Returns int which is the bucket index, or -1 if the capacity is too large.
func (*RenderArena) attributeWriterBucketIndex(capacity int) int {
	switch {
	case capacity <= 2:
		return 0
	case capacity <= 4:
		return 1
	case capacity <= 8:
		return 2
	case capacity <= 10:
		return 3
	case capacity <= 12:
		return 4
	case capacity <= 16:
		return 5
	default:
		return -1
	}
}

// growAttrWriterBucket doubles the capacity of the attribute writer bucket at the given
// index.
//
// Takes index (int) which specifies the bucket index to grow.
func (a *RenderArena) growAttrWriterBucket(index int) {
	growSlabBucket(&a.attributeWriterSlabs[index], func(c int) []*DirectWriter { return make([]*DirectWriter, 0, c) })
}

// growDirectWriters doubles the capacity of the direct writers slice.
func (a *RenderArena) growDirectWriters() {
	newSize := len(a.directWriters) * 2
	newDWs := make([]DirectWriter, newSize)
	copy(newDWs, a.directWriters)
	a.directWriters = newDWs
}

// growByteBufs doubles the capacity of the byte buffer pool.
func (a *RenderArena) growByteBufs() {
	newSize := len(a.byteBufs) * 2
	newBufs := make([][]byte, newSize)
	copy(newBufs, a.byteBufs)
	for i := len(a.byteBufs); i < newSize; i++ {
		newBufs[i] = make([]byte, 0, defaultByteBufCap)
	}
	a.byteBufs = newBufs
}

// growAnnotations doubles the capacity of the annotations slice.
func (a *RenderArena) growAnnotations() {
	newSize := len(a.annotations) * 2
	newAnnots := make([]RuntimeAnnotation, newSize)
	copy(newAnnots, a.annotations)
	a.annotations = newAnnots
}

// rootNodesBucketIndex returns the bucket index for a given capacity.
//
// Takes capacity (int) which specifies the required node capacity.
//
// Returns int which is the bucket index, or -1 if capacity exceeds 128.
func (*RenderArena) rootNodesBucketIndex(capacity int) int {
	switch {
	case capacity <= 1:
		return 0
	case capacity <= 2:
		return 1
	case capacity <= 4:
		return 2
	case capacity <= 6:
		return 3
	case capacity <= 8:
		return 4
	case capacity <= 10:
		return 5
	case capacity <= 12:
		return 6
	case capacity <= 16:
		return 7
	case capacity <= 24:
		return 8
	case capacity <= 32:
		return 9
	case capacity <= 48:
		return 10
	case capacity <= 64:
		return 11
	case capacity <= 96:
		return 12
	case capacity <= 128:
		return 13
	default:
		return -1
	}
}

//revive:enable:add-constant

// growRootNodesBucket doubles the capacity of the root nodes bucket at the given index.
//
// Takes index (int) which specifies the bucket index to grow.
func (a *RenderArena) growRootNodesBucket(index int) {
	growSlabBucket(&a.rootNodesSlabs[index], func(c int) []*TemplateNode { return make([]*TemplateNode, 0, c) })
}

// resetNodes clears all nodes in the arena and resets the index to zero.
func (a *RenderArena) resetNodes() {
	clear(a.nodes[:a.nodeIndex])
	a.nodeIndex = 0

	if len(a.nodes) > maxNodeCount {
		a.nodes = make([]TemplateNode, initialNodeCount)
	}
}

// resetChildSlabs clears and resets all child slab buckets in the arena.
func (a *RenderArena) resetChildSlabs() {
	for i := range a.childSlabs {
		resetSlabBucket(&a.childSlabs[i], initialChildCounts[i], func(c int) []*TemplateNode { return make([]*TemplateNode, 0, c) })
	}
}

// resetAttrSlabs clears all attribute slabs and returns them to initial state.
func (a *RenderArena) resetAttrSlabs() {
	for i := range a.attributeSlabs {
		resetSlabBucket(&a.attributeSlabs[i], initialAttrCounts[i], func(c int) []HTMLAttribute { return make([]HTMLAttribute, 0, c) })
	}
}

// resetAttrWriterSlabs clears all attribute writer slabs and shrinks oversized buckets
// back to their initial capacity.
func (a *RenderArena) resetAttrWriterSlabs() {
	for i := range a.attributeWriterSlabs {
		resetSlabBucket(&a.attributeWriterSlabs[i], initialWriterCounts[i], func(c int) []*DirectWriter { return make([]*DirectWriter, 0, c) })
	}
}

// resetDirectWriters clears all direct writers and prepares them for reuse.
func (a *RenderArena) resetDirectWriters() {
	for i := range a.directWriterIndex {
		a.directWriters[i].resetForArena()
	}
	a.directWriterIndex = 0

	if len(a.directWriters) > maxDirectWriters {
		a.directWriters = make([]DirectWriter, initialDirectWriters)
	}
}

// resetByteBufs clears all byte buffers and resets the index for reuse.
func (a *RenderArena) resetByteBufs() {
	for i := range a.byteBufferIndex {
		if cap(a.byteBufs[i]) > maxByteBufCapacity {
			a.byteBufs[i] = make([]byte, 0, defaultByteBufCap)
		} else {
			a.byteBufs[i] = a.byteBufs[i][:0]
		}
	}
	a.byteBufferIndex = 0

	if len(a.byteBufs) > maxByteBufs {
		a.byteBufs = make([][]byte, initialByteBufs)
		for i := range a.byteBufs {
			a.byteBufs[i] = make([]byte, 0, defaultByteBufCap)
		}
	}
}

// resetAnnotations clears all annotations and resets the index to zero.
func (a *RenderArena) resetAnnotations() {
	clear(a.annotations[:a.annotationIndex])
	a.annotationIndex = 0

	if len(a.annotations) > maxAnnotations {
		a.annotations = make([]RuntimeAnnotation, initialAnnotations)
	}
}

// resetAST clears the AST state and marks it as unused.
func (a *RenderArena) resetAST() {
	a.ast = TemplateAST{}
	a.astUsed = false
}

// resetRootNodesSlabs clears all root node slabs and shrinks oversized buckets.
func (a *RenderArena) resetRootNodesSlabs() {
	for i := range a.rootNodesSlabs {
		resetSlabBucket(&a.rootNodesSlabs[i], initialRootNodesCounts[i], func(c int) []*TemplateNode { return make([]*TemplateNode, 0, c) })
	}
}

// slabBytes returns the total bytes held across all slabs in the arena.
//
// Returns int64 which is the combined slab size in bytes.
func (a *RenderArena) slabBytes() int64 {
	total := int64(len(a.nodes))*templateNodeSize +
		int64(len(a.directWriters))*directWriterSize +
		int64(len(a.annotations))*runtimeAnnotationSize
	for index := range a.byteBufs {
		total += int64(cap(a.byteBufs[index]))
	}
	for index := range a.childSlabs {
		total += int64(len(a.childSlabs[index].backing)*a.childSlabs[index].cap) * nodePointerSize
	}
	for index := range a.attributeSlabs {
		total += int64(len(a.attributeSlabs[index].backing)*a.attributeSlabs[index].cap) * htmlAttributeSize
	}
	for index := range a.attributeWriterSlabs {
		total += int64(len(a.attributeWriterSlabs[index].backing)*a.attributeWriterSlabs[index].cap) * writerPointerSize
	}
	for index := range a.rootNodesSlabs {
		total += int64(len(a.rootNodesSlabs[index].backing)*a.rootNodesSlabs[index].cap) * nodePointerSize
	}
	return total
}

// shrinkToShare drops grown slabs and clears helper scratch when the arena exceeds its
// share of the retained-memory budget, keeping pooled arenas within budget.
func (a *RenderArena) shrinkToShare() {
	if share := arenaSlabShare.Load(); share > 0 && a.slabBytes() > share {
		initialiseArena(a)
	}
}

// GetArena retrieves a RenderArena from the pool.
//
// When the pool could not be built it hands out a short-lived arena that the pool does
// not track. Return every arena with PutArena or PutTree, so its slabs are reused.
//
// Returns *RenderArena which is a reusable arena, either from the pool or short-lived.
func GetArena() *RenderArena {
	if pool := loadArenaPool(); pool != nil {
		if arena := pool.Get(); arena != nil {
			return arena
		}
	}
	return newUnpooledArena()
}

// PutArena returns a RenderArena to the pool.
//
// The pool runs Reset on the arena when it is put back. Short-lived arenas made when the
// pool could not be built (heapFallback) are left for the garbage collector instead.
//
// Takes arena (*RenderArena) which is the arena to return to the pool.
func PutArena(arena *RenderArena) {
	if arena == nil || arena.heapFallback {
		return
	}
	pool := arenaPool.Load()
	if pool == nil {
		return
	}
	pool.Put(arena)
}

// arenaPoolMax returns the most arenas the pool keeps across garbage collections: a
// couple per processor, which covers concurrent renders without holding memory for idle
// bursts, and never more than fresh arenas fit in the retained-memory budget. Each kept
// arena may then grow to its share of the budget.
//
// Returns int which is the growth ceiling, or 0 when the budget holds no arena.
func arenaPoolMax() int {
	return min(runtime.GOMAXPROCS(0)*arenasKeptPerProcessor, int(arenaRetainedBytes.Load()/arenaFootprintBytes()))
}

// SetArenaRetainedBytes sets the memory budget for the arenas the pool keeps across
// garbage collections and rebuilds the pool. A budget below one arena turns pooling off,
// so every render gets an arena the garbage collector frees.
//
// Takes budget (int64) which is the budget in bytes.
func SetArenaRetainedBytes(budget int64) {
	setArenaBudget(budget)
}

// setArenaBudget updates the retention budget and discards the current pool.
//
// Takes budget (int64) which limits retained bytes. Negative budgets count as zero.
//
// Concurrency: Budget updates and pool construction share a lock.
func setArenaBudget(budget int64) {
	arenaPoolMutex.Lock()
	defer arenaPoolMutex.Unlock()
	arenaRetainedBytes.Store(max(budget, 0))
	if kept := arenaPoolMax(); kept > 0 {
		arenaSlabShare.Store(arenaRetainedBytes.Load() / int64(kept))
	} else {
		arenaSlabShare.Store(0)
	}
	arenaPool.Store(nil)
	arenaPoolBuildFailed.Store(false)
}

// loadArenaPool builds the arena pool on first use.
//
// Returns *stablepool.Pool[RenderArena] which is nil if the budget cannot hold an arena
// or pool construction fails.
//
// Concurrency: Concurrent callers share the pool and serialise its construction.
func loadArenaPool() *stablepool.Pool[RenderArena] {
	if pool := arenaPool.Load(); pool != nil {
		return pool
	}
	if arenaPoolBuildFailed.Load() || arenaPoolMax() == 0 {
		return nil
	}
	arenaPoolMutex.Lock()
	defer arenaPoolMutex.Unlock()
	if pool := arenaPool.Load(); pool != nil {
		return pool
	}
	if arenaPoolBuildFailed.Load() {
		return nil
	}
	storeFreshArenaPool()
	return arenaPool.Load()
}

// arenaFootprintBytes returns the bytes one freshly initialised arena holds in its slabs.
//
// Returns int64 which is the footprint, always positive.
func arenaFootprintBytes() int64 {
	total := int64(initialNodeCount)*templateNodeSize +
		int64(initialDirectWriters)*directWriterSize +
		int64(initialByteBufs)*defaultByteBufCap +
		int64(initialAnnotations)*runtimeAnnotationSize
	for index, capacity := range childBucketCaps {
		total += int64(initialChildCounts[index]*capacity) * nodePointerSize
	}
	for index, capacity := range attributeBucketCapacities {
		total += int64(initialAttrCounts[index]*capacity) * htmlAttributeSize
	}
	for index, capacity := range attributeWriterBucketCapacities {
		total += int64(initialWriterCounts[index]*capacity) * writerPointerSize
	}
	for index, capacity := range rootNodesBucketCaps {
		total += int64(initialRootNodesCounts[index]*capacity) * nodePointerSize
	}
	return total
}

// ResetArenaPool discards the current pool so the next GetArena can build a fresh one.
//
// Concurrency: Callers may reset the pool while other goroutines acquire or return
// arenas.
func ResetArenaPool() {
	arenaPoolMutex.Lock()
	defer arenaPoolMutex.Unlock()
	arenaPool.Store(nil)
	arenaPoolBuildFailed.Store(false)
}

// storeFreshArenaPool replaces the arena pool under arenaPoolMutex.
//
// The caller must hold the mutex. If construction fails, the function logs the error
// once, clears the pool so GetArena can allocate short-lived arenas, and records the
// failure so later calls do not retry until the budget changes or the pool is reset.
func storeFreshArenaPool() {
	if arenaPoolMax() == 0 {
		arenaPool.Store(nil)
		return
	}
	pool, err := newArenaPool()
	if err != nil {
		ctx, l := logger_domain.From(context.Background(), log)
		l.Error(ctx, "Could not build render arena pool, falling back to unpooled arenas",
			logger_domain.Error(err))
		arenaPool.Store(nil)
		arenaPoolBuildFailed.Store(true)
		return
	}
	arenaPool.Store(pool)
}

// newArenaPool builds a fresh stablepool of RenderArenas.
//
// The pool keeps its arenas across garbage collections, because each one holds large
// slabs that are costly to rebuild. It keeps at most arenaPoolMax of them; past that, and
// for arenas returned after a burst, the pool's overflow hands out and takes back arenas
// the garbage collector can free. An arena a caller never returns therefore costs at most
// one kept slot and never blocks reuse.
//
// Returns *stablepool.Pool[RenderArena] which is the freshly built pool.
// Returns error when the pool settings are rejected.
func newArenaPool() (*stablepool.Pool[RenderArena], error) {
	pool, err := stablepool.New[RenderArena](
		initialiseArena,
		(*RenderArena).Reset,
		1,
		stablepool.WithGrowth[RenderArena](arenaPoolMax()),
		stablepool.WithOverflow[RenderArena](),
	)
	if err != nil {
		return nil, fmt.Errorf("creating render arena pool: %w", err)
	}
	return pool, nil
}

// newUnpooledArena creates an arena that is not tracked by the pool. PutArena drops it
// for the garbage collector.
//
// Returns *RenderArena which is a fully initialised, short-lived arena.
func newUnpooledArena() *RenderArena {
	arena := new(RenderArena)
	initialiseArena(arena)
	arena.heapFallback = true
	return arena
}

// initialiseArena allocates the initial slabs on a freshly created arena. The pool calls
// it once for each arena it creates.
//
// Takes a (*RenderArena) which is the zero-valued arena to populate with initial slabs.
func initialiseArena(a *RenderArena) {
	a.nodes = make([]TemplateNode, initialNodeCount)
	a.directWriters = make([]DirectWriter, initialDirectWriters)
	a.byteBufs = make([][]byte, initialByteBufs)
	a.annotations = make([]RuntimeAnnotation, initialAnnotations)

	for i := range a.byteBufs {
		a.byteBufs[i] = make([]byte, 0, defaultByteBufCap)
	}

	for i, bucketCap := range childBucketCaps {
		a.childSlabs[i] = newSlabBucket(initialChildCounts[i], bucketCap, func(c int) []*TemplateNode { return make([]*TemplateNode, 0, c) })
	}

	for i, bucketCap := range attributeBucketCapacities {
		a.attributeSlabs[i] = newSlabBucket(initialAttrCounts[i], bucketCap, func(c int) []HTMLAttribute { return make([]HTMLAttribute, 0, c) })
	}

	for i, bucketCap := range attributeWriterBucketCapacities {
		a.attributeWriterSlabs[i] = newSlabBucket(initialWriterCounts[i], bucketCap, func(c int) []*DirectWriter { return make([]*DirectWriter, 0, c) })
	}

	for i, bucketCap := range rootNodesBucketCaps {
		a.rootNodesSlabs[i] = newSlabBucket(initialRootNodesCounts[i], bucketCap, func(c int) []*TemplateNode { return make([]*TemplateNode, 0, c) })
	}
}

// newSlabBucket creates a new slab bucket with pre-allocated slices.
//
// Takes count (int) which specifies the number of slices to create.
// Takes sliceCap (int) which sets the initial capacity of each slice.
// Takes makeSlice (func(int) T) which creates a new slice of the given capacity.
//
// Returns slabBucket[T] which contains the allocated backing slices.
func newSlabBucket[T any](count, sliceCap int, makeSlice func(int) T) slabBucket[T] {
	b := slabBucket[T]{
		backing: make([]T, count),
		cap:     sliceCap,
		used:    0,
	}
	for i := range b.backing {
		b.backing[i] = makeSlice(sliceCap)
	}
	return b
}

// getSliceFromBucket retrieves the next available slot from a bucket.
//
// Takes bucket (*slabBucket[T]) which holds the backing storage.
// Takes grow (func(int)) which expands the bucket when full.
// Takes bucketIndex (int) which identifies the bucket to grow.
// Takes reset (func(*T)) which clears the slot before returning.
//
// Returns *T which is a pointer to the allocated slot.
// Returns T which is a copy of the reset value.
func getSliceFromBucket[T any](
	bucket *slabBucket[T],
	grow func(int),
	bucketIndex int,
	reset func(*T),
) (*T, T) {
	if bucket.used >= len(bucket.backing) {
		grow(bucketIndex)
	}

	backing := &bucket.backing[bucket.used]
	bucket.used++
	reset(backing)
	return backing, *backing
}

// growSlabBucket doubles the capacity of a slab bucket's backing store.
//
// Takes bucket (*slabBucket[T]) which is the bucket to grow.
// Takes makeSlice (func(int) T) which creates new slices with the given capacity.
func growSlabBucket[T any](bucket *slabBucket[T], makeSlice func(int) T) {
	newCount := len(bucket.backing) * 2
	if newCount == 0 {
		newCount = 2
	}
	newBacking := make([]T, newCount)
	copy(newBacking, bucket.backing)
	for i := len(bucket.backing); i < newCount; i++ {
		newBacking[i] = makeSlice(bucket.cap)
	}
	bucket.backing = newBacking
}

// resetSlabBucket clears all used slices in the bucket and resets it for reuse.
//
// When the backing array has grown beyond the initial count multiplied by the maximum
// bucket multiplier, it reallocates the backing array to the initial size.
//
// Takes bucket (*slabBucket[T]) which is the bucket to reset.
// Takes initialCount (int) which is the target size for the backing array.
// Takes makeSlice (func(int) T) which creates new slices of the given capacity.
func resetSlabBucket[T ~[]E, E any](bucket *slabBucket[T], initialCount int, makeSlice func(int) T) {
	for j := range bucket.used {
		clear(bucket.backing[j])
	}
	bucket.used = 0

	if len(bucket.backing) > initialCount*maxBucketMultiplier {
		bucket.backing = make([]T, initialCount)
		for j := range bucket.backing {
			bucket.backing[j] = makeSlice(bucket.cap)
		}
	}
}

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
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
)

type arenaLayoutRecord struct {
	text    string
	x       float64
	y       float64
	width   float64
	boxType BoxType
}

func TestBucketSlab_AllocIsZeroLengthCappedAndDisjoint(t *testing.T) {
	t.Parallel()
	s := newBucketSlab[int](16)

	first := s.alloc(4)
	assert.Empty(t, first)
	assert.Equal(t, 4, cap(first))

	for i := range 4 {
		first = append(first, 100+i)
	}
	second := s.alloc(4)
	for i := range 4 {
		second = append(second, 200+i)
	}
	assert.Equal(t, []int{100, 101, 102, 103}, first)
	assert.Equal(t, []int{200, 201, 202, 203}, second)
}

func TestBucketSlab_AppendInBucketGrowsAcrossSlabBoundary(t *testing.T) {
	t.Parallel()
	s := newBucketSlab[int](8)

	var listA, listB []int
	for i := range 10 {
		listA = appendInBucket(&s, listA, i)
		listB = appendInBucket(&s, listB, 1000+i)
	}

	wantA := make([]int, 10)
	wantB := make([]int, 10)
	for i := range 10 {
		wantA[i] = i
		wantB[i] = 1000 + i
	}
	assert.Equal(t, wantA, listA)
	assert.Equal(t, wantB, listB)
}

func TestBucketSlab_ResetClearsAndRewinds(t *testing.T) {
	t.Parallel()
	s := newBucketSlab[int](8)
	bucket := s.alloc(4)
	bucket = append(bucket, 1, 2, 3, 4)
	require.Equal(t, 4, s.index)

	s.reset()
	assert.Equal(t, 0, s.index)
	assert.Equal(t, []int{0, 0, 0, 0}, s.slab[:4])
	assert.Equal(t, []int{0, 0, 0, 0}, bucket, "the bucket shares the cleared slab")
}

func TestLayoutArena_GetPutNewStyleAndReset(t *testing.T) {
	t.Parallel()
	arena := GetLayoutArena()
	require.NotNil(t, arena)

	first := arena.NewStyle(&ComputedStyle{})
	second := arena.NewStyle(&ComputedStyle{})
	require.NotNil(t, first)
	require.NotNil(t, second)
	assert.NotSame(t, first, second)

	arena.Reset()
	assert.Equal(t, 0, arena.styleIndex)
	assert.Equal(t, 0, arena.boxIndex)
	assert.Equal(t, 0, arena.fragmentIndex)

	PutLayoutArena(arena)
	assert.NotPanics(t, func() { PutLayoutArena(nil) })
}

func TestNewBoxAndFragment_NilArenaHeapFallback(t *testing.T) {
	t.Parallel()
	style := DefaultComputedStyle()
	box := newLayoutBoxIn(nil, BoxBlock, &style, nil)
	require.NotNil(t, box)
	fragment := newFragmentIn(nil, Fragment{})
	require.NotNil(t, fragment)
}

func TestBucketSlab_ResetShrinksOversizedSlab(t *testing.T) {
	t.Parallel()
	s := newBucketSlab[int](4)
	for range 4 * layoutArenaRetainFactor {
		s.alloc(2)
	}
	require.Greater(t, len(s.slab), 4*layoutArenaRetainFactor)

	s.reset()
	assert.Len(t, s.slab, 4)
	assert.Equal(t, 0, s.index)
}

func TestResetSlab(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		slab        []int
		used        int
		initialSize int
		wantLength  int
	}{
		{name: "keeps slab within retain limit", slab: []int{1, 2, 3, 4}, used: 2, initialSize: 4, wantLength: 4},
		{name: "replaces oversized slab", slab: make([]int, 4*layoutArenaRetainFactor+1), used: 3, initialSize: 4, wantLength: 4},
		{name: "used beyond length is clamped", slab: []int{1, 2}, used: 5, initialSize: 2, wantLength: 2},
		{name: "zero initial size keeps slab", slab: []int{1, 2, 3}, used: 3, initialSize: 0, wantLength: 3},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			result := resetSlab(testCase.slab, testCase.used, testCase.initialSize)
			assert.Len(t, result, testCase.wantLength)
			for _, value := range result[:min(testCase.used, len(result))] {
				assert.Zero(t, value)
			}
		})
	}
}

func TestGrowSlab(t *testing.T) {
	t.Parallel()
	assert.Len(t, growSlab([]int(nil), 4), 4)
	assert.Len(t, growSlab(make([]int, 3), 4), 6)
}

func TestLayoutArena_GrowKeepsEarlierPointersValid(t *testing.T) {
	t.Parallel()
	arena := GetLayoutArena()
	t.Cleanup(func() { PutLayoutArena(arena) })

	style := DefaultComputedStyle()
	first := arena.newBox(BoxBlock, &style, nil)
	first.Text = "first"
	for range layoutArenaInitialBoxes {
		arena.newBox(BoxBlock, &style, first)
	}
	assert.Greater(t, len(arena.boxes), layoutArenaInitialBoxes)
	assert.Equal(t, "first", first.Text)
	assert.Same(t, arena, first.arenaOrNil())

	firstFragment := arena.newFragment(&Fragment{Box: first, ContentWidth: 7})
	for range layoutArenaInitialFragments {
		arena.newFragment(&Fragment{Box: first})
	}
	assert.Greater(t, len(arena.fragments), layoutArenaInitialFragments)
	assert.InDelta(t, 7.0, firstFragment.ContentWidth, 1e-9)

	firstStyle := arena.NewStyle(&ComputedStyle{FontSize: 9})
	for range layoutArenaInitialStyles {
		arena.NewStyle(&style)
	}
	assert.Greater(t, len(arena.styles), layoutArenaInitialStyles)
	assert.InDelta(t, 9.0, firstStyle.FontSize, 1e-9)
}

func TestLayoutArena_GrownSlabStartsAtIndexZero(t *testing.T) {
	t.Parallel()

	arena := new(LayoutArena)
	initialiseLayoutArena(arena)
	arena.heapFallback = true

	style := DefaultComputedStyle()
	for range layoutArenaInitialStyles {
		arena.NewStyle(&style)
	}
	assert.Equal(t, layoutArenaInitialStyles, arena.styleIndex)
	grownStyle := arena.NewStyle(&style)
	assert.Equal(t, 1, arena.styleIndex)
	assert.Same(t, &arena.styles[0], grownStyle)

	for range layoutArenaInitialBoxes {
		arena.newBox(BoxBlock, &style, nil)
	}
	assert.Equal(t, layoutArenaInitialBoxes, arena.boxIndex)
	grownBox := arena.newBox(BoxBlock, &style, nil)
	assert.Equal(t, 1, arena.boxIndex)
	assert.Same(t, &arena.boxes[0], grownBox)

	for range layoutArenaInitialFragments {
		arena.newFragment(&Fragment{Box: grownBox})
	}
	assert.Equal(t, layoutArenaInitialFragments, arena.fragmentIndex)
	grownFragment := arena.newFragment(&Fragment{Box: grownBox})
	assert.Equal(t, 1, arena.fragmentIndex)
	assert.Same(t, &arena.fragments[0], grownFragment)
}

func TestLayoutArena_ResetShrinksGrownSlabs(t *testing.T) {
	t.Parallel()
	arena := new(LayoutArena)
	initialiseLayoutArena(arena)
	arena.heapFallback = true

	arena.boxes = make([]LayoutBox, layoutArenaInitialBoxes*layoutArenaRetainFactor+1)
	arena.boxIndex = 2
	arena.segmentScratch = make([]byte, 0, layoutArenaInitialTextBytes*layoutArenaRetainFactor+1)

	arena.Reset()

	assert.Len(t, arena.boxes, layoutArenaInitialBoxes)
	assert.Zero(t, cap(arena.segmentScratch))
	assert.Zero(t, arena.boxIndex)
}

func TestNewLayoutBoxIn_UsesArena(t *testing.T) {
	t.Parallel()
	arena := GetLayoutArena()
	t.Cleanup(func() { PutLayoutArena(arena) })

	style := DefaultComputedStyle()
	parent := newLayoutBoxIn(arena, BoxBlock, &style, nil)
	child := newLayoutBoxIn(arena, BoxInline, &style, parent)

	assert.Same(t, arena, parent.arena)
	assert.Same(t, parent, child.Parent)
	assert.Equal(t, BoxInline, child.Type)
	assert.Equal(t, 2, arena.boxIndex)

	fragment := newFragmentIn(child.arenaOrNil(), Fragment{Box: child})
	assert.Same(t, child, fragment.Box)
	assert.Equal(t, 1, arena.fragmentIndex)
}

func TestArenaOrNil_NilBox(t *testing.T) {
	t.Parallel()
	var box *LayoutBox
	assert.Nil(t, box.arenaOrNil())
}

func TestAppendBoxIn(t *testing.T) {
	t.Parallel()
	style := DefaultComputedStyle()
	box := newLayoutBox(BoxBlock, &style, nil)

	heapList := appendBoxIn(nil, nil, box)
	assert.Equal(t, []*LayoutBox{box}, heapList)

	arena := GetLayoutArena()
	t.Cleanup(func() { PutLayoutArena(arena) })
	var arenaList []*LayoutBox
	for range bucketMinimumCapacity + 1 {
		arenaList = appendBoxIn(arena, arenaList, box)
	}
	assert.Len(t, arenaList, bucketMinimumCapacity+1)
	assert.Equal(t, bucketMinimumCapacity*2, cap(arenaList))
}

func TestNewFragmentSliceIn(t *testing.T) {
	t.Parallel()
	heapSlice := newFragmentSliceIn(nil, 3)
	assert.Empty(t, heapSlice)
	assert.Equal(t, 3, cap(heapSlice))

	arena := GetLayoutArena()
	t.Cleanup(func() { PutLayoutArena(arena) })
	arenaSlice := newFragmentSliceIn(arena, 5)
	assert.Empty(t, arenaSlice)
	assert.Equal(t, 5, cap(arenaSlice))
}

func TestArenaStringIn(t *testing.T) {
	t.Parallel()
	assert.Empty(t, arenaStringIn(nil, nil))
	assert.Equal(t, "heap", arenaStringIn(nil, []byte("heap")))

	arena := GetLayoutArena()
	t.Cleanup(func() { PutLayoutArena(arena) })
	source := []byte("segment")
	text := arenaStringIn(arena, source)
	copy(source, "xxxxxxx")
	assert.Equal(t, "segment", text)
	assert.Equal(t, len("segment"), arena.textBytes.index)
}

func TestPutLayoutArena_DropsHeapFallback(t *testing.T) {
	t.Parallel()
	arena := new(LayoutArena)
	initialiseLayoutArena(arena)
	arena.heapFallback = true
	arena.boxIndex = 3

	PutLayoutArena(arena)

	assert.Equal(t, 3, arena.boxIndex)
}

func TestNewLayoutArenaPool(t *testing.T) {
	t.Parallel()
	pool, err := newLayoutArenaPool()
	require.NoError(t, err)
	require.NotNil(t, pool)
	assert.Equal(t, layoutArenaPoolCapacity, pool.Cap())
	assert.Equal(t, layoutArenaPoolMax, pool.MaxCap())
}

func TestLayoutArena_LayoutMatchesHeapLayout(t *testing.T) {
	t.Parallel()

	heapRecords := layoutWrappedParagraph(t, nil)

	arena := GetLayoutArena()
	t.Cleanup(func() { PutLayoutArena(arena) })
	arenaRecords := layoutWrappedParagraph(t, arena)

	require.Greater(t, len(heapRecords), 3, "the narrow width makes the text wrap")
	assert.Equal(t, heapRecords, arenaRecords)
	assert.Positive(t, arena.boxIndex)
	assert.Positive(t, arena.fragmentIndex)
	assert.Positive(t, arena.textBytes.index, "wrapped segments are copied into the arena")
	assert.True(t, slices.ContainsFunc(arenaRecords, func(record arenaLayoutRecord) bool {
		return strings.HasSuffix(record.text, "-")
	}), "a soft hyphen at the line end shows as a visible hyphen")
}

func layoutWrappedParagraph(t *testing.T, arena *LayoutArena) []arenaLayoutRecord {
	t.Helper()

	textNode := func(text string) *ast_domain.TemplateNode {
		return &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: text}
	}
	paragraph := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "p",
		Children: []*ast_domain.TemplateNode{
			textNode("the quick brown fox jumps over the lazy dog extra\u00ADordinarily often"),
		},
	}
	hyphenParagraph := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "p",
		Children: []*ast_domain.TemplateNode{textNode("abcd abcde\u00ADfghij klm")},
	}
	listItem := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "li",
		Children: []*ast_domain.TemplateNode{textNode("item text that wraps too")},
	}
	paragraphStyle := DefaultComputedStyle()
	paragraphStyle.Display = DisplayBlock
	paragraphStyle.Width = DimensionPt(60)
	listStyle := DefaultComputedStyle()
	listStyle.Display = DisplayListItem
	listStyle.Width = DimensionPt(60)

	input := newTestBoxTreeInput(
		&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{paragraph, hyphenParagraph, listItem}},
		StyleMap{paragraph: &paragraphStyle, hyphenParagraph: &paragraphStyle, listItem: &listStyle},
		nil, nil, nil,
	)
	input.Arena = arena
	root, err := BuildBoxTree(t.Context(), input)
	require.NoError(t, err)

	_, err = LayoutBoxTree(t.Context(), root, &mockFontMetrics{}, nil)
	require.NoError(t, err)

	var records []arenaLayoutRecord
	var walk func(box *LayoutBox)
	walk = func(box *LayoutBox) {
		if box.Text != "" {
			records = append(records, arenaLayoutRecord{
				text:    box.Text,
				x:       box.ContentX,
				y:       box.ContentY,
				width:   box.ContentWidth,
				boxType: box.Type,
			})
		}
		for _, child := range box.Children {
			walk(child)
		}
	}
	walk(root)
	return records
}

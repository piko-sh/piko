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
package variantlayers

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestGenerate_IsDeterministicAndKeepsStorageKeysUnique(t *testing.T) {
	t.Parallel()

	data := []byte{4, 0, 0, 2, 0, 0, 0, 1, 2, 3, 0, 0, 0, 1, 0, 9, 8, 7, 6, 5}
	first := Generate(data)
	second := Generate(data)
	require.Equal(t, first, second, "the same input generates the same artefact")

	seen := make(map[string]struct{}, len(first.ActualVariants))
	for index := range first.ActualVariants {
		key := first.ActualVariants[index].StorageKey
		assert.NotContains(t, seen, key, "storage key %s is generated twice", key)
		seen[key] = struct{}{}
	}
}

func TestDescendsFrom_FollowsRecordedParentsByContent(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source", ContentHash: "s1"},
		{VariantID: "minified", ContentHash: "m1", Transform: registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "s1"}},
		{VariantID: "minified_br", ContentHash: "b1", Transform: registry_dto.VariantTransform{ParentVariantID: "minified", ParentContentHash: "m1"}},
		{VariantID: "source", ContentHash: "s2"},
	}}

	assert.True(t, DescendsFrom(artefact, &artefact.ActualVariants[2], &artefact.ActualVariants[0]))
	assert.False(t, DescendsFrom(artefact, &artefact.ActualVariants[2], &artefact.ActualVariants[3]))
	assert.False(t, DescendsFrom(artefact, &artefact.ActualVariants[0], &artefact.ActualVariants[0]))
}

func TestByteSource_ReturnsZeroOnceTheInputRunsOut(t *testing.T) {
	t.Parallel()

	source := &byteSource{data: []byte{7}, position: 0}

	assert.Equal(t, 2, source.next(5), "the first choice is the byte modulo the limit")
	assert.Equal(t, 0, source.next(5), "an exhausted source always chooses the first option")
	assert.Equal(t, 1, source.position, "an exhausted source does not advance")
}

func TestByteSource_ChanceAcceptsOnlyTheFirstOutcomes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		data     []byte
		expected bool
	}{
		{name: "an outcome below the numerator accepts", data: []byte{2}, expected: true},
		{name: "an outcome at the numerator rejects", data: []byte{3}, expected: false},
		{name: "an outcome that wraps below the numerator accepts", data: []byte{4}, expected: true},
		{name: "an exhausted source accepts", data: nil, expected: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			source := &byteSource{data: testCase.data, position: 0}
			assert.Equal(t, testCase.expected, source.chance(3, 4))
		})
	}
}

func TestGenerate_EmptyInputGivesOneRuntimeLayerWithOnlyASource(t *testing.T) {
	t.Parallel()

	artefact := Generate(nil)

	require.Len(t, artefact.ActualVariants, 3, "an exhausted source grows the chain to minified")
	variant := findVariant(t, artefact, VariantSource)
	assert.Equal(t, registry_dto.ProducerRuntime, variant.Producer)
	assert.Empty(t, variant.BuildRelease)
	assert.Equal(t, registry_dto.KindSource, variant.Kind)
	assert.Equal(t, "layer0-source", variant.ContentHash)
	assert.Equal(t, "generated", artefact.ID)
}

func TestGenerate_KeepsLayerInvariantsAcrossManyInputs(t *testing.T) {
	t.Parallel()

	const inputCount = 512
	for seed := range inputCount {
		data := generatedInput(seed)
		artefact := Generate(data)

		assert.Equal(t, artefact, Generate(data), "seed %d is not deterministic", seed)
		assertGeneratedInvariants(t, artefact)
	}
}

func TestGenerateLayerShape_ChoosesProducerAndRelease(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		expectedRelease string
		data            []byte
		expectedMinutes int
		expectedProduce registry_dto.VariantProducer
	}{
		{
			name:            "runtime layers have no release",
			data:            []byte{1, 0},
			expectedMinutes: 1,
			expectedProduce: registry_dto.ProducerRuntime,
			expectedRelease: "",
		},
		{
			name:            "legacy layers have no producer or release",
			data:            []byte{2, 1},
			expectedMinutes: 2,
			expectedProduce: registry_dto.ProducerUnknown,
			expectedRelease: "",
		},
		{
			name:            "build layers carry a chosen release",
			data:            []byte{3, 2, 1},
			expectedMinutes: 3,
			expectedProduce: registry_dto.ProducerBuild,
			expectedRelease: "rel-b",
		},
		{
			name:            "the last producer choice is also a build layer",
			data:            []byte{0, 3, 2},
			expectedMinutes: 0,
			expectedProduce: registry_dto.ProducerBuild,
			expectedRelease: "rel-c",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			layer := generateLayerShape(&byteSource{data: testCase.data, position: 0}, 2)

			assert.Equal(t, "layer2", layer.label)
			assert.Equal(t, baseTime.Add(time.Duration(testCase.expectedMinutes)*time.Minute), layer.createdAt)
			assert.Equal(t, testCase.expectedProduce, layer.producer)
			assert.Equal(t, testCase.expectedRelease, layer.release)
		})
	}
}

func TestAppendLayer_CanReuseAnEarlierSourceHash(t *testing.T) {
	t.Parallel()

	layer := layerShape{label: "layer1", createdAt: baseTime, release: "", producer: registry_dto.ProducerRuntime}
	source := &byteSource{data: []byte{0, 1, 0, 3}, position: 0}

	variants, sourceHashes := appendLayer(source, layer, nil, []string{"layer0-source", "other-source"})

	require.NotEmpty(t, variants)
	assert.Equal(t, "other-source", variants[0].ContentHash, "the reused hash replaces the layer's own")
	assert.Equal(t, []string{"layer0-source", "other-source", "other-source"}, sourceHashes)
}

func TestAppendLayer_StopsAtTheSourceWhenTheChainDoesNotGrow(t *testing.T) {
	t.Parallel()

	layer := layerShape{label: "layer0", createdAt: baseTime, release: "rel-a", producer: registry_dto.ProducerBuild}
	source := &byteSource{data: []byte{0, 3, 0}, position: 0}

	variants, sourceHashes := appendLayer(source, layer, nil, nil)

	require.Len(t, variants, 1)
	assert.Equal(t, VariantSource, variants[0].VariantID)
	assert.Equal(t, "rel-a", variants[0].BuildRelease)
	assert.Equal(t, []string{"layer0-source"}, sourceHashes)
}

func TestNewDerived_RecordsLineageFaults(t *testing.T) {
	t.Parallel()

	parent := registry_dto.Variant{VariantID: VariantSource, ContentHash: "layer0-source"}
	layer := layerShape{label: "layer0", createdAt: baseTime, release: "", producer: registry_dto.ProducerRuntime}
	cleanVersion := capabilities_dto.Version(capabilities_dto.CapabilityMinifyJS)

	testCases := []struct {
		name            string
		expectedHash    string
		expectedParent  string
		data            []byte
		expectedVersion uint32
		expectedKind    registry_dto.VariantKind
	}{
		{
			name:            "an intact lineage points at the parent",
			data:            []byte{1, 0, 4},
			expectedKind:    registry_dto.KindDerived,
			expectedParent:  VariantSource,
			expectedHash:    "layer0-source",
			expectedVersion: cleanVersion,
		},
		{
			name:            "a replaced parent hash matches no variant",
			data:            []byte{1, 0, 0},
			expectedKind:    registry_dto.KindDerived,
			expectedParent:  VariantSource,
			expectedHash:    "replaced",
			expectedVersion: cleanVersion,
		},
		{
			name:            "the parent hash can point at another layer's source",
			data:            []byte{1, 0, 1, 1},
			expectedKind:    registry_dto.KindDerived,
			expectedParent:  VariantSource,
			expectedHash:    "layer1-source",
			expectedVersion: cleanVersion,
		},
		{
			name:            "a bumped capability version is recorded",
			data:            []byte{1, 0, 2},
			expectedKind:    registry_dto.KindDerived,
			expectedParent:  VariantSource,
			expectedHash:    "layer0-source",
			expectedVersion: cleanVersion + 1,
		},
		{
			name:            "a missing transform drops the lineage",
			data:            []byte{0, 0, 3},
			expectedKind:    registry_dto.KindUnknown,
			expectedParent:  "",
			expectedHash:    "",
			expectedVersion: 0,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			source := &byteSource{data: testCase.data, position: 0}
			variant := newDerived(source, layer, VariantCompiled, &parent,
				[]string{"layer0-source", "layer1-source"}, nil)

			assert.Equal(t, testCase.expectedKind, variant.Kind)
			assert.Equal(t, testCase.expectedParent, variant.Transform.ParentVariantID)
			assert.Equal(t, testCase.expectedHash, variant.Transform.ParentContentHash)
			assert.Equal(t, testCase.expectedVersion, variant.Transform.CapabilityVersion)
		})
	}
}

func TestNewEncoded_NamesLegacyAndTaggedChildren(t *testing.T) {
	t.Parallel()

	parent := registry_dto.Variant{VariantID: VariantMinified, ContentHash: "layer0-minified"}
	layer := layerShape{label: "layer0", createdAt: baseTime, release: "", producer: registry_dto.ProducerUnknown}

	t.Run("legacy children carry the encoding in their ID", func(t *testing.T) {
		t.Parallel()

		source := &byteSource{data: []byte{1, 0, 1, 0, 4}, position: 0}
		variant := newEncoded(source, layer, &parent, []string{"layer0-source"})

		assert.Equal(t, "minified_br", variant.VariantID)
		assert.Equal(t, "layer0/minified_br/legacy", variant.StorageKey)
		assert.True(t, variant.MetadataTags.IsEmpty())
	})

	t.Run("tagged children carry the encoding in their tags", func(t *testing.T) {
		t.Parallel()

		source := &byteSource{data: []byte{0, 1, 1, 0, 4}, position: 0}
		variant := newEncoded(source, layer, &parent, []string{"layer0-source"})

		assert.Equal(t, "minified-gzip", variant.VariantID)
		assert.Equal(t, "layer0/minified-gzip/tagged", variant.StorageKey)
		encoding, found := variant.MetadataTags.GetByName("contentEncoding")
		require.True(t, found)
		assert.Equal(t, EncodingGzip, encoding)
	})
}

func TestShuffle_PermutesWithoutLosingVariants(t *testing.T) {
	t.Parallel()

	variants := []registry_dto.Variant{{VariantID: "a"}, {VariantID: "b"}, {VariantID: "c"}}

	shuffle(&byteSource{data: []byte{0, 0}, position: 0}, variants)

	assert.Equal(t, []string{"b", "c", "a"}, variantIDsOf(variants))
}

func TestVariantIDs_ListsDistinctIDsInOrderThenAbsent(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "minified"},
		{VariantID: "source"},
		{VariantID: "minified"},
	}}

	assert.Equal(t, []string{"minified", "source", "absent"}, VariantIDs(artefact))
	assert.Equal(t, []string{"absent"}, VariantIDs(&registry_dto.ArtefactMeta{}))
}

func TestDescendsFrom_StopsAtAMissingParent(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source", ContentHash: "s1"},
		{VariantID: "minified", ContentHash: "m1", Transform: registry_dto.VariantTransform{ParentVariantID: "compiled_js", ParentContentHash: "gone"}},
	}}

	assert.False(t, DescendsFrom(artefact, &artefact.ActualVariants[1], &artefact.ActualVariants[0]))
}

func TestDescendsFrom_GivesUpOnACycleAfterTheDepthBound(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source", ContentHash: "s1"},
		{VariantID: "a", ContentHash: "a1", Transform: registry_dto.VariantTransform{ParentVariantID: "b", ParentContentHash: "b1"}},
		{VariantID: "b", ContentHash: "b1", Transform: registry_dto.VariantTransform{ParentVariantID: "a", ParentContentHash: "a1"}},
	}}

	assert.False(t, DescendsFrom(artefact, &artefact.ActualVariants[1], &artefact.ActualVariants[0]))
}

func TestRankOf_ComparesRuntimeThenPreferredReleaseThenAge(t *testing.T) {
	t.Parallel()

	older := baseTime
	newer := baseTime.Add(time.Minute)
	runtimeOld := registry_dto.Variant{Producer: registry_dto.ProducerRuntime, CreatedAt: older}
	preferredNew := registry_dto.Variant{Producer: registry_dto.ProducerBuild, BuildRelease: "rel-a", CreatedAt: newer}
	otherNew := registry_dto.Variant{Producer: registry_dto.ProducerBuild, BuildRelease: "rel-b", CreatedAt: newer}
	otherOld := registry_dto.Variant{Producer: registry_dto.ProducerBuild, BuildRelease: "rel-b", CreatedAt: older}

	testCases := []struct {
		name          string
		preferRelease string
		left          *registry_dto.Variant
		right         *registry_dto.Variant
		expected      int
	}{
		{name: "runtime beats a newer preferred build", preferRelease: "rel-a", left: &runtimeOld, right: &preferredNew, expected: 1},
		{name: "a build loses to runtime", preferRelease: "rel-a", left: &preferredNew, right: &runtimeOld, expected: -1},
		{name: "the preferred release beats another release", preferRelease: "rel-a", left: &preferredNew, right: &otherNew, expected: 1},
		{name: "another release loses to the preferred one", preferRelease: "rel-a", left: &otherOld, right: &preferredNew, expected: -1},
		{name: "with no preference the newer variant wins", preferRelease: "", left: &preferredNew, right: &otherOld, expected: 1},
		{name: "equal ranks compare as equal", preferRelease: "", left: &preferredNew, right: &otherNew, expected: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			left := RankOf(testCase.left, testCase.preferRelease)
			right := RankOf(testCase.right, testCase.preferRelease)
			assert.Equal(t, testCase.expected, left.Compare(right))
		})
	}
}

func TestIndexOf_MatchesByPositionNotValue(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source"},
		{VariantID: "minified"},
	}}
	outside := artefact.ActualVariants[1]

	assert.Equal(t, 1, IndexOf(artefact, &artefact.ActualVariants[1]))
	assert.Equal(t, -1, IndexOf(artefact, &outside), "a copy of a variant is not one of the artefact's variants")
}

func assertGeneratedInvariants(t *testing.T, artefact *registry_dto.ArtefactMeta) {
	t.Helper()

	sources := 0
	for index := range artefact.ActualVariants {
		variant := &artefact.ActualVariants[index]
		assert.Contains(t, variant.StorageKey, "layer", "every storage key is prefixed with its layer label")

		if variant.VariantID == VariantSource {
			sources++
			assert.Equal(t, registry_dto.KindSource, variant.Kind)
		}
		if variant.Producer == registry_dto.ProducerBuild {
			assert.Contains(t, Releases, variant.BuildRelease)
		} else {
			assert.Empty(t, variant.BuildRelease)
		}
		assert.Equal(t, IndexOf(artefact, variant), index)
	}
	assert.GreaterOrEqual(t, sources, 1)
	assert.LessOrEqual(t, sources, maximumLayers)
}

func findVariant(t *testing.T, artefact *registry_dto.ArtefactMeta, variantID string) *registry_dto.Variant {
	t.Helper()

	for index := range artefact.ActualVariants {
		if artefact.ActualVariants[index].VariantID == variantID {
			return &artefact.ActualVariants[index]
		}
	}
	require.Failf(t, "variant not found", "no variant with ID %q", variantID)
	return nil
}

func generatedInput(seed int) []byte {
	const inputLength = 96
	data := make([]byte, inputLength)
	state := uint32(seed)*2654435761 + 1
	for index := range data {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		data[index] = byte(state)
	}
	return data
}

func variantIDsOf(variants []registry_dto.Variant) []string {
	ids := make([]string, 0, len(variants))
	for index := range variants {
		ids = append(ids, variants[index].VariantID)
	}
	return ids
}

func TestGenerate_KeepsStorageKeysUniqueForEveryInput(t *testing.T) {
	t.Parallel()

	const inputs = 512
	for seed := range inputs {
		data := make([]byte, 64)
		for index := range data {
			data[index] = byte((seed*31 + index*17 + seed*index) % 251)
		}
		artefact := Generate(data)
		seen := make(map[string]struct{}, len(artefact.ActualVariants))
		for index := range artefact.ActualVariants {
			key := artefact.ActualVariants[index].StorageKey
			require.NotContains(t, seen, key, "input %d generates storage key %s twice", seed, key)
			seen[key] = struct{}{}
		}
	}
}

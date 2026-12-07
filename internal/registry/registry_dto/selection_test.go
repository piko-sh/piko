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

package registry_dto_test

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/testutil/variantlayers"
)

const (
	generatedSelectionCases = 400
	generatedSelectionBytes = 96
)

var (
	selectionMatchers = map[string]func(*registry_dto.Variant) bool{
		"source tag": func(variant *registry_dto.Variant) bool {
			return variant.MetadataTags.Get(registry_dto.TagType) == "source"
		},
		"component entrypoint": func(variant *registry_dto.Variant) bool {
			return variant.MetadataTags.Get(registry_dto.TagType) == "component-js" &&
				variant.MetadataTags.Get(registry_dto.TagRole) == "entrypoint"
		},
		"minified svg tag": func(variant *registry_dto.Variant) bool {
			return variant.MetadataTags.Get(registry_dto.TagType) == "minified-svg"
		},
		"minified id": func(variant *registry_dto.Variant) bool {
			return variant.VariantID == variantlayers.VariantMinified
		},
		"gzip tag": func(variant *registry_dto.Variant) bool {
			return variant.MetadataTags.Get(registry_dto.TagContentEncoding) == variantlayers.EncodingGzip
		},
	}
)

func sourceVariant(contentHash string) registry_dto.Variant {
	return registry_dto.Variant{
		VariantID:   "source",
		StorageKey:  "source/" + contentHash,
		ContentHash: contentHash,
		Status:      registry_dto.VariantStatusReady,
		Kind:        registry_dto.KindSource,
		Producer:    registry_dto.ProducerBuild,
		CreatedAt:   time.Unix(1000, 0),
	}
}

func derivedVariant(variantID, storageKey, parentHash string) registry_dto.Variant {
	return registry_dto.Variant{
		VariantID:   variantID,
		StorageKey:  storageKey,
		ContentHash: "hash-" + storageKey,
		Status:      registry_dto.VariantStatusReady,
		Kind:        registry_dto.KindDerived,
		Producer:    registry_dto.ProducerBuild,
		CreatedAt:   time.Unix(1000, 0),
		Transform: registry_dto.VariantTransform{
			ParentVariantID:   "source",
			ParentContentHash: parentHash,
			CapabilityName:    string(capabilities_dto.CapabilityImageTransform),
			CapabilityVersion: capabilities_dto.Version(capabilities_dto.CapabilityImageTransform),
		},
	}
}

func TestSelectSourceAlwaysValid(t *testing.T) {
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1")}}
	got := artefact.SelectVariant("source", "")
	require.NotNil(t, got)
	assert.Equal(t, "source/h1", got.StorageKey)
}

func TestDerivedValidWhenParentMatches(t *testing.T) {
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		sourceVariant("h1"),
		derivedVariant("image_w360", "gen/360", "h1"),
	}}
	got := artefact.SelectVariant("image_w360", "")
	require.NotNil(t, got, "a derived variant whose parent matches must be selectable")
	assert.Equal(t, "gen/360", got.StorageKey)
}

func TestDerivedStaleWhenSourceReplaced(t *testing.T) {
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		sourceVariant("h1"),
		derivedVariant("image_w360", "gen/360", "h1"),
	}}

	upload := sourceVariant("h2")
	upload.Producer = registry_dto.ProducerRuntime
	upload.CreatedAt = time.Unix(2000, 0)
	artefact.ActualVariants = append(artefact.ActualVariants, upload)

	source := artefact.SelectVariant("source", "")
	require.NotNil(t, source)
	assert.Equal(t, "h2", source.ContentHash, "the runtime upload must shadow the build source")

	derived := artefact.SelectVariant("image_w360", "")
	assert.Nil(t, derived,
		"the derived variant was made from the old source, so it must not be served by name after the upload")
}

func TestDerivedStaleWhenCapabilityVersionMoves(t *testing.T) {
	stale := derivedVariant("image_w360", "gen/360", "h1")
	stale.Transform.CapabilityVersion = 999

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1"), stale}}
	got := artefact.SelectVariant("image_w360", "")
	assert.Nil(t, got, "a variant whose capability version differs from the current one is stale")
}

func TestStaleStatusNotSelected(t *testing.T) {
	stale := derivedVariant("image_w360", "gen/360", "h1")
	stale.Status = registry_dto.VariantStatusStale

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1"), stale}}
	assert.Nil(t, artefact.SelectVariant("image_w360", ""),
		"a STALE variant must not be served by name")
}

func TestSelectByStorageKeyIgnoresValidity(t *testing.T) {
	stale := derivedVariant("image_w360", "gen/360", "h1")
	stale.Status = registry_dto.VariantStatusStale

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1"), stale}}
	got := artefact.SelectVariantByStorageKey("gen/360")
	require.NotNil(t, got, "a storage-key lookup is a request for those specific bytes and must resolve")
	assert.Equal(t, "gen/360", got.StorageKey)
}

func TestRuntimeVariantWinsItsID(t *testing.T) {
	build := derivedVariant("image_w360", "gen/build", "h1")
	runtime := derivedVariant("image_w360", "gen/runtime", "h1")
	runtime.Producer = registry_dto.ProducerRuntime

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1"), build, runtime}}
	got := artefact.SelectVariant("image_w360", "")
	require.NotNil(t, got)
	assert.Equal(t, "gen/runtime", got.StorageKey, "a runtime variant must win its ID over a build one")
}

func TestPreferReleaseWins(t *testing.T) {
	relA := derivedVariant("image_w360", "gen/relA", "h1")
	relA.BuildRelease = "rel-A"
	relB := derivedVariant("image_w360", "gen/relB", "h1")
	relB.BuildRelease = "rel-B"
	relB.CreatedAt = time.Unix(3000, 0)

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1"), relA, relB}}
	got := artefact.SelectVariant("image_w360", "rel-A")
	require.NotNil(t, got)
	assert.Equal(t, "gen/relA", got.StorageKey, "the instance's own release must win over a newer other release")
}

func TestUnknownKindStatusGatedOnly(t *testing.T) {
	ready := derivedVariant("legacy", "gen/legacy", "h1")
	ready.Kind = registry_dto.KindUnknown
	ready.Transform = registry_dto.VariantTransform{}

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h1"), ready}}
	require.NotNil(t, artefact.SelectVariant("legacy", ""),
		"a ready unstamped variant must still be served (backward compatibility)")

	artefact.ActualVariants[1].Status = registry_dto.VariantStatusStale
	assert.Nil(t, artefact.SelectVariant("legacy", ""),
		"a stale unstamped variant must not be served")
}

func TestSelfDependencyDoesNotRecurseForever(t *testing.T) {
	loop := derivedVariant("loop", "gen/loop", "hash-gen/loop")
	loop.Transform.ParentVariantID = "loop"

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{loop}}
	assert.Nil(t, artefact.SelectVariant("loop", ""),
		"a self-dependent variant must be treated as invalid, not recurse until the stack overflows")
}

func wideDeepArtefact(levels, candidatesPer, winnerIndex int) (*registry_dto.ArtefactMeta, string) {
	meta := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{sourceVariant("h0")}}
	parentID := "source"
	parentHash := "h0"
	topKey := ""
	for level := 1; level <= levels; level++ {
		levelID := fmt.Sprintf("L%d", level)
		levelHash := fmt.Sprintf("c%d", level)
		for candidate := range candidatesPer {
			storageKey := fmt.Sprintf("%s/%d", levelID, candidate)
			derived := derivedVariant(levelID, storageKey, parentHash)
			derived.ContentHash = levelHash
			derived.Transform.ParentVariantID = parentID
			derived.CreatedAt = time.Unix(int64(1000+candidate), 0)
			if level == levels && candidate == winnerIndex {
				derived.Producer = registry_dto.ProducerRuntime
				topKey = storageKey
			}
			meta.ActualVariants = append(meta.ActualVariants, derived)
		}
		parentID = levelID
		parentHash = levelHash
	}
	return meta, topKey
}

func TestSelectVariantMemoisesWideDeepGraph(t *testing.T) {
	const (
		levels        = 7
		candidatesPer = 12
		winnerIndex   = 7
	)

	artefact, winnerKey := wideDeepArtefact(levels, candidatesPer, winnerIndex)

	done := make(chan *registry_dto.Variant, 1)
	go func() {
		done <- artefact.SelectVariant("L7", "")
	}()

	select {
	case got := <-done:
		require.NotNil(t, got, "the top level must resolve to a valid variant")
		assert.Equal(t, winnerKey, got.StorageKey,
			"the runtime-produced top candidate must win its ID")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "SelectVariant did not finish; parent resolution is not memoised")
	}
}

func lineageChain(label string, producer registry_dto.VariantProducer, createdAt time.Time) []registry_dto.Variant {
	variant := func(id, parentID, parentHash string, kind registry_dto.VariantKind, tags map[string]string) registry_dto.Variant {
		return registry_dto.Variant{
			CreatedAt:    createdAt,
			MetadataTags: registry_dto.TagsFromMap(tags),
			VariantID:    id,
			StorageKey:   label + "/" + id,
			ContentHash:  label + "-" + id,
			Status:       registry_dto.VariantStatusReady,
			Kind:         kind,
			Producer:     producer,
			Transform:    registry_dto.VariantTransform{ParentVariantID: parentID, ParentContentHash: parentHash},
		}
	}
	source := variant("source", "", "", registry_dto.KindSource, nil)
	compiled := variant("compiled_js", "source", source.ContentHash, registry_dto.KindDerived, map[string]string{"type": "component-js", "role": "entrypoint"})
	minified := variant("minified", "compiled_js", compiled.ContentHash, registry_dto.KindDerived, nil)
	gzip := variant("gzip", "minified", minified.ContentHash, registry_dto.KindDerived, map[string]string{"contentEncoding": "gzip"})
	return []registry_dto.Variant{source, compiled, minified, gzip}
}

func TestSelectEncodedVariant_FollowsTheBaseLineage(t *testing.T) {
	t.Parallel()

	built := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	build := lineageChain("build", registry_dto.ProducerBuild, built)
	runtime := lineageChain("runtime", registry_dto.ProducerRuntime, built.Add(time.Minute))
	artefact := &registry_dto.ArtefactMeta{ActualVariants: append(append([]registry_dto.Variant{}, build...), runtime...)}

	assert.Equal(t, "build/gzip", artefact.SelectEncodedVariant(&build[1], "gzip").StorageKey,
		"the build URL is served with the build chain's gzip")
	assert.Equal(t, "runtime/gzip", artefact.SelectEncodedVariant(&runtime[1], "gzip").StorageKey,
		"the runtime URL is served with the runtime chain's gzip, though the build's is listed first")
	assert.Nil(t, artefact.SelectEncodedVariant(&runtime[1], "br"), "no br exists")
}

func TestSelectEncodedVariant_RespectsStatus(t *testing.T) {
	t.Parallel()

	chain := lineageChain("only", registry_dto.ProducerRuntime, time.Now())
	chain[3].Status = registry_dto.VariantStatusStale
	artefact := &registry_dto.ArtefactMeta{ActualVariants: chain}

	assert.Nil(t, artefact.SelectEncodedVariant(&chain[1], "gzip"),
		"a stale encoding is not served; the uncompressed base is")
}

func TestSelectEncodedVariant_KeepsUnrecordedLineageServable(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source"},
		{VariantID: "source_br"},
		{VariantID: "tagged", MetadataTags: registry_dto.TagsFromMap(map[string]string{"contentEncoding": "gzip"})},
	}}

	require.NotNil(t, artefact.SelectEncodedVariant(&artefact.ActualVariants[0], "br"))
	assert.Equal(t, "source_br", artefact.SelectEncodedVariant(&artefact.ActualVariants[0], "br").VariantID)
	assert.Equal(t, "tagged", artefact.SelectEncodedVariant(&artefact.ActualVariants[0], "gzip").VariantID)
}

func TestServableVariantMatching_PrefersTheServableChain(t *testing.T) {
	t.Parallel()

	built := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	build := lineageChain("build", registry_dto.ProducerBuild, built)
	runtime := lineageChain("runtime", registry_dto.ProducerRuntime, built.Add(time.Minute))
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{runtime[0], build[0], build[1], build[2], build[3], runtime[1], runtime[2], runtime[3]}}
	isEntrypoint := func(variant *registry_dto.Variant) bool {
		return variant.MetadataTags.Get(registry_dto.TagRole) == "entrypoint"
	}

	selected := artefact.ServableVariantMatching(isEntrypoint, "")

	require.NotNil(t, selected)
	assert.Equal(t, "runtime/compiled_js", selected.StorageKey)
}

func TestServableVariantByID_FallsBackWhileARebuildIsPending(t *testing.T) {
	t.Parallel()

	build := lineageChain("build", registry_dto.ProducerBuild, time.Now())
	edited := build[0]
	edited.StorageKey, edited.ContentHash, edited.Producer = "edit/source", "edit-source", registry_dto.ProducerRuntime
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{edited, build[0], build[1]}}

	assert.Nil(t, artefact.SelectVariant("compiled_js", ""), "the build module no longer matches the edited source")
	selected := artefact.ServableVariantByID("compiled_js", "")
	require.NotNil(t, selected, "the last module stays servable until the edit is compiled")
	assert.Equal(t, "build/compiled_js", selected.StorageKey)
}

func TestServableVariantByID_AppliesTheOnePrecedence(t *testing.T) {
	t.Parallel()

	now := time.Now()
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "source", BuildRelease: "relA", StorageKey: "build/relA/source", CreatedAt: now.Add(-time.Hour)},
		{VariantID: "source", BuildRelease: "relB", StorageKey: "build/relB/source", CreatedAt: now},
	}}

	assert.Equal(t, "relA", artefact.ServableVariantByID("source", "relA").BuildRelease, "a canary prefers its own release")
	assert.Equal(t, "relB", artefact.ServableVariantByID("source", "").BuildRelease, "otherwise the newest wins")
	assert.Nil(t, artefact.ServableVariantByID("missing", "relA"))

	artefact.ActualVariants = append(artefact.ActualVariants,
		registry_dto.Variant{VariantID: "source", Producer: registry_dto.ProducerRuntime, StorageKey: "runtime/source", CreatedAt: now.Add(-2 * time.Hour)})
	assert.Equal(t, "runtime/source", artefact.ServableVariantByID("source", "relA").StorageKey,
		"a runtime write layers over every release")
}

func TestServableVariantByID_SkipsVariantsWithoutBytes(t *testing.T) {
	t.Parallel()

	now := time.Now()
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
		{VariantID: "hls_720p", Kind: registry_dto.KindDerived, Status: registry_dto.VariantStatusStale, StorageKey: "older", CreatedAt: now.Add(-time.Hour),
			Transform: registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "gone"}},
		{VariantID: "hls_720p", Kind: registry_dto.KindDerived, Status: registry_dto.VariantStatusPending, StorageKey: "pending", CreatedAt: now,
			Transform: registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "gone"}},
	}}

	selected := artefact.ServableVariantByID("hls_720p", "")
	require.NotNil(t, selected)
	assert.Equal(t, "older", selected.StorageKey, "a pending variant has no bytes to serve")
}

func TestSelection_EveryReaderAgreesWithTheOwnerOverGeneratedLayers(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(20261210, 3))
	for range generatedSelectionCases {
		data := make([]byte, generatedSelectionBytes)
		for index := range data {
			data[index] = byte(random.UintN(256))
		}
		assertSelectionProperties(t, data)
	}
}

func FuzzSelection_EveryReaderAgreesWithTheOwner(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0})
	f.Add([]byte{4, 0, 0, 2, 0, 0, 0, 1, 2, 3, 0, 0, 0, 1, 0})
	f.Add([]byte{1, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 2, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{2, 1, 2, 1, 0, 0, 1, 0, 0, 0, 0, 0, 2, 0, 0, 0, 1, 1, 0, 4, 1, 0, 0})
	f.Add([]byte{3, 0, 3, 0, 1, 2, 0, 0, 3, 1, 1, 2, 0, 0, 0, 0, 2, 5, 9, 1, 0, 2, 7, 4, 1, 0, 0, 6})
	f.Add([]byte("runtime layer over two build releases with a dev edit pending"))
	f.Add([]byte{4, 3, 2, 1, 0, 255, 254, 253, 252, 251, 250, 128, 64, 32, 16, 8, 4, 2, 1})

	f.Fuzz(func(t *testing.T, data []byte) {
		assertSelectionProperties(t, data)
	})
}

func assertSelectionProperties(t *testing.T, data []byte) {
	t.Helper()
	artefact := variantlayers.Generate(data)
	for _, preferRelease := range variantlayers.PreferReleases {
		for _, id := range variantlayers.VariantIDs(artefact) {
			assertSelectVariantIsTheBestValid(t, data, artefact, id, preferRelease)
			assertServableVariantByIDFallsBackByPrecedence(t, data, artefact, id, preferRelease)
		}
		for name, match := range selectionMatchers {
			assertServableVariantMatchingNamesTheServableVariant(t, data, artefact, name, match, preferRelease)
		}
	}
	for _, id := range variantlayers.VariantIDs(artefact) {
		base := artefact.ServableVariantByID(id, "")
		if base == nil {
			continue
		}
		for _, encoding := range variantlayers.Encodings {
			assertEncodedVariantDescendsFromTheBase(t, data, artefact, base, encoding)
		}
		for name, match := range selectionMatchers {
			assertDescendantDescendsFromTheBase(t, data, artefact, base, name, match)
		}
	}
}

func assertSelectVariantIsTheBestValid(t *testing.T, data []byte, artefact *registry_dto.ArtefactMeta, id, preferRelease string) {
	t.Helper()
	valid := filterVariants(artefact, func(candidate *registry_dto.Variant) bool {
		return candidate.VariantID == id && artefact.IsVariantValid(candidate, preferRelease)
	})
	selected := artefact.SelectVariant(id, preferRelease)
	if len(valid) == 0 {
		assert.Nil(t, selected, "no valid %q exists, so none is selected (input %v)", id, data)
		return
	}
	require.NotNil(t, selected, "a valid %q exists, so one is selected (input %v)", id, data)
	assertTopRanked(t, data, artefact, selected, valid, preferRelease, "SelectVariant("+id+")")
}

func assertServableVariantByIDFallsBackByPrecedence(t *testing.T, data []byte, artefact *registry_dto.ArtefactMeta, id, preferRelease string) {
	t.Helper()
	servable := artefact.ServableVariantByID(id, preferRelease)
	if selected := artefact.SelectVariant(id, preferRelease); selected != nil {
		assert.Same(t, selected, servable, "ServableVariantByID(%q, %q) must be SelectVariant's choice (input %v)", id, preferRelease, data)
		return
	}
	withBytes := filterVariants(artefact, func(candidate *registry_dto.Variant) bool {
		return candidate.VariantID == id && hasBytes(candidate)
	})
	if len(withBytes) == 0 {
		assert.Nil(t, servable, "no %q has bytes, so none is servable (input %v)", id, data)
		return
	}
	require.NotNil(t, servable, "a %q with bytes exists, so one is servable (input %v)", id, data)
	assertTopRanked(t, data, artefact, servable, withBytes, preferRelease, "ServableVariantByID("+id+")")
}

func assertServableVariantMatchingNamesTheServableVariant(
	t *testing.T,
	data []byte,
	artefact *registry_dto.ArtefactMeta,
	name string,
	match func(*registry_dto.Variant) bool,
	preferRelease string,
) {
	t.Helper()
	matching := filterVariants(artefact, match)
	result := artefact.ServableVariantMatching(match, preferRelease)
	if len(matching) == 0 {
		assert.Nil(t, result, "nothing matches %s (input %v)", name, data)
		return
	}
	require.NotNil(t, result, "a variant matches %s (input %v)", name, data)
	servable := artefact.ServableVariantByID(matching[0].VariantID, preferRelease)
	if servable != nil && match(servable) {
		assert.Same(t, servable, result, "%s must serve the registry's servable %q (input %v)", name, matching[0].VariantID, data)
		return
	}
	assert.Same(t, matching[0], result, "%s falls back to the first match (input %v)", name, data)
}

func assertEncodedVariantDescendsFromTheBase(t *testing.T, data []byte, artefact *registry_dto.ArtefactMeta, base *registry_dto.Variant, encoding string) {
	t.Helper()
	legacyID := base.VariantID + "_" + encoding
	accepts := func(candidate *registry_dto.Variant) bool {
		return candidate.MetadataTags.Get(registry_dto.TagContentEncoding) == encoding || candidate.VariantID == legacyID
	}
	assertDescendantRule(t, data, artefact, base, accepts, artefact.SelectEncodedVariant(base, encoding), "SelectEncodedVariant("+base.StorageKey+", "+encoding+")")
}

func assertDescendantDescendsFromTheBase(
	t *testing.T,
	data []byte,
	artefact *registry_dto.ArtefactMeta,
	base *registry_dto.Variant,
	name string,
	match func(*registry_dto.Variant) bool,
) {
	t.Helper()
	assertDescendantRule(t, data, artefact, base, match, artefact.SelectDescendant(base, match), "SelectDescendant("+base.StorageKey+", "+name+")")
}

func assertDescendantRule(
	t *testing.T,
	data []byte,
	artefact *registry_dto.ArtefactMeta,
	base *registry_dto.Variant,
	match func(*registry_dto.Variant) bool,
	result *registry_dto.Variant,
	label string,
) {
	t.Helper()
	accepted := filterVariants(artefact, func(candidate *registry_dto.Variant) bool {
		return !sameStoredVariant(candidate, base) && match(candidate)
	})
	recorded := filterSlice(accepted, func(candidate *registry_dto.Variant) bool {
		return candidate.Transform.ParentVariantID != ""
	})
	if len(recorded) == 0 {
		unrecorded := filterSlice(accepted, func(candidate *registry_dto.Variant) bool {
			return candidate.Status == registry_dto.VariantStatusReady || candidate.Status == ""
		})
		if len(unrecorded) == 0 {
			assert.Nil(t, result, "%s has no candidate (input %v)", label, data)
			return
		}
		assert.Same(t, unrecorded[0], result, "%s keeps the first unrecorded legacy candidate (input %v)", label, data)
		return
	}
	descendants := filterSlice(recorded, func(candidate *registry_dto.Variant) bool {
		return candidate.Status == registry_dto.VariantStatusReady && variantlayers.DescendsFrom(artefact, candidate, base)
	})
	if len(descendants) == 0 {
		assert.Nil(t, result, "%s must not serve a variant from another lineage (input %v)", label, data)
		return
	}
	require.NotNil(t, result, "%s has a ready descendant to serve (input %v)", label, data)
	assert.True(t, variantlayers.DescendsFrom(artefact, result, base), "%s served %s, which does not descend from the base (input %v)", label, result.StorageKey, data)
	newest := descendants[0]
	for _, candidate := range descendants[1:] {
		if candidate.CreatedAt.After(newest.CreatedAt) {
			newest = candidate
		}
	}
	assert.Same(t, newest, result, "%s must serve the newest descendant, earliest listed on a tie (input %v)", label, data)
}

func assertTopRanked(
	t *testing.T,
	data []byte,
	artefact *registry_dto.ArtefactMeta,
	chosen *registry_dto.Variant,
	candidates []*registry_dto.Variant,
	preferRelease string,
	label string,
) {
	t.Helper()
	assert.Contains(t, candidates, chosen, "%s chose %s, which is not a candidate (input %v)", label, chosen.StorageKey, data)
	chosenRank := variantlayers.RankOf(chosen, preferRelease)
	chosenIndex := variantlayers.IndexOf(artefact, chosen)
	for _, candidate := range candidates {
		order := variantlayers.RankOf(candidate, preferRelease).Compare(chosenRank)
		assert.LessOrEqual(t, order, 0, "%s chose %s, but %s outranks it with preference %q (input %v)",
			label, chosen.StorageKey, candidate.StorageKey, preferRelease, data)
		if order == 0 {
			assert.LessOrEqual(t, chosenIndex, variantlayers.IndexOf(artefact, candidate),
				"%s chose %s, but the equal-ranked %s is listed first (input %v)", label, chosen.StorageKey, candidate.StorageKey, data)
		}
	}
}

func filterVariants(artefact *registry_dto.ArtefactMeta, keep func(*registry_dto.Variant) bool) []*registry_dto.Variant {
	var kept []*registry_dto.Variant
	for index := range artefact.ActualVariants {
		if keep(&artefact.ActualVariants[index]) {
			kept = append(kept, &artefact.ActualVariants[index])
		}
	}
	return kept
}

func filterSlice(variants []*registry_dto.Variant, keep func(*registry_dto.Variant) bool) []*registry_dto.Variant {
	var kept []*registry_dto.Variant
	for _, variant := range variants {
		if keep(variant) {
			kept = append(kept, variant)
		}
	}
	return kept
}

func hasBytes(variant *registry_dto.Variant) bool {
	return variant.Status == registry_dto.VariantStatusReady || variant.Status == registry_dto.VariantStatusStale || variant.Status == ""
}

func sameStoredVariant(left, right *registry_dto.Variant) bool {
	return left.VariantID == right.VariantID && left.StorageKey == right.StorageKey && left.ContentHash == right.ContentHash
}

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

// Package variantlayers generates registry artefacts for testing variant selection.
//
// Byte inputs reproduce each chain of release, runtime or legacy variants for fuzz tests.
// The independent selection rules cover shared hashes, missing parents and equal creation
// times.
package variantlayers

import (
	"fmt"
	"strconv"
	"time"

	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// maximumLayers bounds the number of producer layers in one artefact.
	maximumLayers = 5

	// maximumLineageDepth bounds a lineage walk, matching the registry's own bound.
	maximumLineageDepth = 8

	// VariantSource is the variant ID of an artefact's original bytes.
	VariantSource = "source"

	// VariantCompiled is the variant ID of a compiled component entrypoint.
	VariantCompiled = "compiled_js"

	// VariantMinified is the variant ID of a minified module or SVG.
	VariantMinified = "minified"

	// VariantGzip is the variant ID of a tagged gzip child.
	VariantGzip = "gzip"

	// EncodingGzip is the gzip content encoding.
	EncodingGzip = "gzip"

	// EncodingBrotli is the brotli content encoding.
	EncodingBrotli = "br"

	// variantsPerLayerEstimate sizes the variant slice for the usual chain length.
	variantsPerLayerEstimate = 8

	// layerMinuteChoices is the number of minute offsets a layer's CreatedAt can take.
	layerMinuteChoices = 4

	// producerChoices is the number of outcomes the producer choice draws from.
	producerChoices = 4

	// derivedChanceNumerator and derivedChanceDenominator give the odds that a chain grows a
	// compiled and then a minified variant.
	derivedChanceNumerator = 3

	// derivedChanceDenominator is the denominator of the chain-growth odds.
	derivedChanceDenominator = 4

	// sharedSourceDenominator gives the 1 in N odds that a layer reuses an earlier layer's
	// source hash.
	sharedSourceDenominator = 4

	// maximumEncodedChildren bounds the encoded children of one layer.
	maximumEncodedChildren = 3

	// unknownKindDenominator gives the 1 in N odds that a derived variant has no kind.
	unknownKindDenominator = 6

	// lineageFaultChoices is the number of outcomes the lineage fault choice draws from;
	// four of them change the recorded lineage.
	lineageFaultChoices = 8

	// lineageFaultMissingTransform is the fault outcome that drops the transform.
	lineageFaultMissingTransform = 3
)

var (
	// Releases lists the build releases a generated layer can belong to.
	Releases = []string{"rel-a", "rel-b", "rel-c"}

	// PreferReleases lists the release preferences a property should check, including none.
	PreferReleases = []string{"", "rel-a", "rel-b", "rel-c", "rel-unknown"}

	// Encodings lists the content encodings a generated artefact can carry.
	Encodings = []string{EncodingGzip, EncodingBrotli}

	// statuses lists the statuses a generated variant can carry, including none.
	statuses = []registry_dto.VariantStatus{
		registry_dto.VariantStatusReady,
		registry_dto.VariantStatusReady,
		registry_dto.VariantStatusStale,
		registry_dto.VariantStatusPending,
		"",
	}

	// baseTime anchors every generated CreatedAt so ties are common.
	baseTime = time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
)

// byteSource reads choices from fuzz input, returning zero once the input runs out.
type byteSource struct {
	// data holds the remaining choices.
	data []byte

	// position is the index of the next choice.
	position int
}

// next returns the next choice in [0, limit).
//
// Takes limit (int) which is the number of options; it must be positive.
//
// Returns int which is the chosen option.
func (source *byteSource) next(limit int) int {
	if source.position >= len(source.data) {
		return 0
	}
	value := int(source.data[source.position])
	source.position++
	return value % limit
}

// chance reports whether the next choice falls in the first numerator of denominator.
//
// Takes numerator (int) which is the count of accepting outcomes.
// Takes denominator (int) which is the count of outcomes.
//
// Returns bool which is true for an accepting outcome.
func (source *byteSource) chance(numerator, denominator int) bool {
	return source.next(denominator) < numerator
}

// layerShape is one producer's identity within a generated artefact.
type layerShape struct {
	// createdAt is the timestamp every variant of the layer carries.
	createdAt time.Time

	// label prefixes every storage key and content hash of the layer.
	label string

	// release is the build release, or empty for a runtime or legacy layer.
	release string

	// producer is the layer's producer.
	producer registry_dto.VariantProducer
}

// Rank is a variant's serving precedence: runtime first, then the preferred release, then
// the newest. A larger rank wins; equal ranks keep the earlier listed variant.
type Rank struct {
	// createdAt is the variant's creation time.
	createdAt time.Time

	// runtime is true for a runtime-produced variant.
	runtime bool

	// preferred is true for a variant of the preferred release.
	preferred bool
}

// Compare orders two ranks.
//
// Takes other (Rank) which is the rank to compare with.
//
// Returns int which is negative, zero or positive as rank is lower, equal or higher.
func (rank Rank) Compare(other Rank) int {
	if rank.runtime != other.runtime {
		return boolOrder(rank.runtime)
	}
	if rank.preferred != other.preferred {
		return boolOrder(rank.preferred)
	}
	return rank.createdAt.Compare(other.createdAt)
}

// Generate builds an artefact from fuzz input.
//
// Takes data ([]byte) which drives every choice; the same bytes give the same artefact.
//
// Returns *registry_dto.ArtefactMeta which holds the generated variants.
func Generate(data []byte) *registry_dto.ArtefactMeta {
	source := &byteSource{data: data, position: 0}
	layerCount := source.next(maximumLayers) + 1
	variants := make([]registry_dto.Variant, 0, layerCount*variantsPerLayerEstimate)
	sourceHashes := make([]string, 0, layerCount)
	for index := range layerCount {
		layer := generateLayerShape(source, index)
		variants, sourceHashes = appendLayer(source, layer, variants, sourceHashes)
	}
	shuffle(source, variants)
	return &registry_dto.ArtefactMeta{
		CreatedAt:       baseTime,
		UpdatedAt:       baseTime,
		ID:              "generated",
		ReleaseID:       "",
		SourcePath:      "",
		Status:          "",
		DesiredProfiles: nil,
		ActualVariants:  variants,
	}
}

// generateLayerShape chooses a layer's producer, release and timestamp.
//
// Takes source (*byteSource) which supplies the choices.
// Takes index (int) which numbers the layer.
//
// Returns layerShape which describes the layer.
func generateLayerShape(source *byteSource, index int) layerShape {
	layer := layerShape{
		label:     fmt.Sprintf("layer%d", index),
		createdAt: baseTime.Add(time.Duration(source.next(layerMinuteChoices)) * time.Minute),
		release:   "",
		producer:  registry_dto.ProducerUnknown,
	}
	switch source.next(producerChoices) {
	case 0:
		layer.producer = registry_dto.ProducerRuntime
	case 1:
		layer.producer = registry_dto.ProducerUnknown
	default:
		layer.producer = registry_dto.ProducerBuild
		layer.release = Releases[source.next(len(Releases))]
	}
	return layer
}

// appendLayer appends one layer's chain of variants.
//
// Two encoded children may pick the same parent and encoding, so they share a variant ID.
// Each one's storage key ends with its position among the layer's encoded children, so
// storage keys stay unique as they are in a real store.
//
// Takes source (*byteSource) which supplies the choices.
// Takes layer (layerShape) which is the layer's identity.
// Takes variants ([]registry_dto.Variant) which receives the chain.
// Takes sourceHashes ([]string) which lists the source hashes of earlier layers.
//
// Returns []registry_dto.Variant which holds the variants with the chain appended.
// Returns []string which holds the source hashes with this layer's appended.
func appendLayer(
	source *byteSource,
	layer layerShape,
	variants []registry_dto.Variant,
	sourceHashes []string,
) ([]registry_dto.Variant, []string) {
	sourceHash := layer.label + "-source"
	if len(sourceHashes) > 0 && source.chance(1, sharedSourceDenominator) {
		sourceHash = sourceHashes[source.next(len(sourceHashes))]
	}
	original := newVariant(source, layer, VariantSource, registry_dto.KindSource, map[string]string{"type": "source"})
	original.ContentHash = sourceHash
	variants = append(variants, original)
	sourceHashes = append(sourceHashes, sourceHash)

	parents := []registry_dto.Variant{original}
	if source.chance(derivedChanceNumerator, derivedChanceDenominator) {
		compiled := newDerived(source, layer, VariantCompiled, &original, sourceHashes,
			map[string]string{"type": "component-js", "role": "entrypoint"})
		variants = append(variants, compiled)
		parents = append(parents, compiled)
		if source.chance(derivedChanceNumerator, derivedChanceDenominator) {
			tags := map[string]string{}
			if source.chance(1, 2) {
				tags["type"] = "minified-svg"
			}
			minified := newDerived(source, layer, VariantMinified, &compiled, sourceHashes, tags)
			variants = append(variants, minified)
			parents = append(parents, minified)
		}
	}
	for childIndex := range source.next(maximumEncodedChildren) {
		parent := &parents[source.next(len(parents))]
		encoded := newEncoded(source, layer, parent, sourceHashes)
		encoded.StorageKey += "/" + strconv.Itoa(childIndex)
		variants = append(variants, encoded)
	}
	return variants, sourceHashes
}

// newVariant builds a variant of the layer with a chosen status.
//
// Takes source (*byteSource) which supplies the choices.
// Takes layer (layerShape) which is the layer's identity.
// Takes variantID (string) which names the variant.
// Takes kind (registry_dto.VariantKind) which is the variant's kind.
// Takes tags (map[string]string) which are the variant's metadata tags.
//
// Returns registry_dto.Variant which is the new variant.
func newVariant(
	source *byteSource,
	layer layerShape,
	variantID string,
	kind registry_dto.VariantKind,
	tags map[string]string,
) registry_dto.Variant {
	return registry_dto.Variant{
		CreatedAt:        layer.createdAt,
		MetadataTags:     registry_dto.TagsFromMap(tags),
		SRIHash:          "",
		Origin:           "",
		StorageKey:       layer.label + "/" + variantID,
		MimeType:         "",
		VariantID:        variantID,
		ContentHash:      layer.label + "-" + variantID,
		Status:           statuses[source.next(len(statuses))],
		StorageBackendID: "",
		BuildRelease:     layer.release,
		BuildHash:        "",
		InputFingerprint: "",
		Transform:        registry_dto.VariantTransform{},
		Chunks:           nil,
		SizeBytes:        0,
		Kind:             kind,
		Producer:         layer.producer,
	}
}

// newDerived builds a derived variant whose recorded parent is usually parent, but can be
// a hash no variant holds, another layer's source, or nothing at all.
//
// Takes source (*byteSource) which supplies the choices.
// Takes layer (layerShape) which is the layer's identity.
// Takes variantID (string) which names the variant.
// Takes parent (*registry_dto.Variant) which is the variant it was derived from.
// Takes sourceHashes ([]string) which lists the source hashes generated so far.
// Takes tags (map[string]string) which are the variant's metadata tags.
//
// Returns registry_dto.Variant which is the derived variant.
func newDerived(
	source *byteSource,
	layer layerShape,
	variantID string,
	parent *registry_dto.Variant,
	sourceHashes []string,
	tags map[string]string,
) registry_dto.Variant {
	kind := registry_dto.KindDerived
	if source.chance(1, unknownKindDenominator) {
		kind = registry_dto.KindUnknown
	}
	variant := newVariant(source, layer, variantID, kind, tags)
	capability := capabilities_dto.CapabilityMinifyJS
	variant.Transform = registry_dto.VariantTransform{
		ParentVariantID:   parent.VariantID,
		ParentContentHash: parent.ContentHash,
		CapabilityName:    string(capability),
		Params:            registry_dto.ProfileParams{},
		CapabilityVersion: capabilities_dto.Version(capability),
	}
	switch source.next(lineageFaultChoices) {
	case 0:
		variant.Transform.ParentContentHash = "replaced"
	case 1:
		variant.Transform.ParentContentHash = sourceHashes[source.next(len(sourceHashes))]
	case 2:
		variant.Transform.CapabilityVersion++
	case lineageFaultMissingTransform:
		variant.Transform = registry_dto.VariantTransform{}
	}
	return variant
}

// newEncoded builds a compressed child of parent, tagged with its encoding or named after
// parent with a legacy suffix.
//
// Takes source (*byteSource) which supplies the choices.
// Takes layer (layerShape) which is the layer's identity.
// Takes parent (*registry_dto.Variant) which is the variant it compresses.
// Takes sourceHashes ([]string) which lists the source hashes generated so far.
//
// Returns registry_dto.Variant which is the encoded variant.
func newEncoded(
	source *byteSource,
	layer layerShape,
	parent *registry_dto.Variant,
	sourceHashes []string,
) registry_dto.Variant {
	encoding := Encodings[source.next(len(Encodings))]
	if source.chance(1, 2) {
		variant := newDerived(source, layer, parent.VariantID+"_"+encoding, parent, sourceHashes, nil)
		variant.StorageKey += "/legacy"
		return variant
	}
	variant := newDerived(source, layer, parent.VariantID+"-"+encoding, parent, sourceHashes,
		map[string]string{"contentEncoding": encoding})
	variant.StorageKey += "/tagged"
	return variant
}

// shuffle permutes variants with choices from source, so lookup order varies.
//
// Takes source (*byteSource) which supplies the choices.
// Takes variants ([]registry_dto.Variant) which is permuted in place.
func shuffle(source *byteSource, variants []registry_dto.Variant) {
	for index := len(variants) - 1; index > 0; index-- {
		other := source.next(index + 1)
		variants[index], variants[other] = variants[other], variants[index]
	}
}

// VariantIDs returns every distinct variant ID in an artefact, in first-listed order.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the variants.
//
// Returns []string which lists the IDs.
func VariantIDs(artefact *registry_dto.ArtefactMeta) []string {
	seen := make(map[string]struct{}, len(artefact.ActualVariants))
	ids := make([]string, 0, len(artefact.ActualVariants))
	for index := range artefact.ActualVariants {
		id := artefact.ActualVariants[index].VariantID
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return append(ids, "absent")
}

// DescendsFrom reports whether variant's recorded lineage reaches ancestor.
//
// Each recorded parent is matched by ID and content hash, as the registry does, for at
// most the registry's lineage depth. This is an independent statement of the rule, so a
// test does not need the code under test to decide it.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the variants.
// Takes variant (*registry_dto.Variant) which is the variant whose lineage is followed.
// Takes ancestor (*registry_dto.Variant) which is the variant to reach.
//
// Returns bool which is true when the recorded chain leads to ancestor's ID and content.
func DescendsFrom(artefact *registry_dto.ArtefactMeta, variant, ancestor *registry_dto.Variant) bool {
	parentID, parentHash := variant.Transform.ParentVariantID, variant.Transform.ParentContentHash
	for range maximumLineageDepth {
		if parentID == "" {
			return false
		}
		if parentID == ancestor.VariantID && parentHash == ancestor.ContentHash {
			return true
		}
		parent := findByContent(artefact, parentID, parentHash)
		if parent == nil {
			return false
		}
		parentID, parentHash = parent.Transform.ParentVariantID, parent.Transform.ParentContentHash
	}
	return false
}

// findByContent returns the first variant with the given ID and content hash.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the variants.
// Takes id (string) which is the variant ID.
// Takes contentHash (string) which is the content hash.
//
// Returns *registry_dto.Variant which is the match, or nil.
func findByContent(artefact *registry_dto.ArtefactMeta, id, contentHash string) *registry_dto.Variant {
	for index := range artefact.ActualVariants {
		candidate := &artefact.ActualVariants[index]
		if candidate.VariantID == id && candidate.ContentHash == contentHash {
			return candidate
		}
	}
	return nil
}

// RankOf returns a variant's precedence for a release preference.
//
// Takes variant (*registry_dto.Variant) which is the variant to rank.
// Takes preferRelease (string) which is the preferred release, or empty.
//
// Returns Rank which is the variant's precedence.
func RankOf(variant *registry_dto.Variant, preferRelease string) Rank {
	return Rank{
		createdAt: variant.CreatedAt,
		runtime:   variant.Producer == registry_dto.ProducerRuntime,
		preferred: preferRelease != "" && variant.BuildRelease == preferRelease,
	}
}

// boolOrder returns 1 for true and -1 for false.
//
// Takes value (bool) which is the flag to order.
//
// Returns int which is the order.
func boolOrder(value bool) int {
	if value {
		return 1
	}
	return -1
}

// IndexOf returns the position of variant within the artefact's variants.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the variants.
// Takes variant (*registry_dto.Variant) which points into the artefact's variants.
//
// Returns int which is the index, or -1 when variant is not one of them.
func IndexOf(artefact *registry_dto.ArtefactMeta, variant *registry_dto.Variant) int {
	for index := range artefact.ActualVariants {
		if &artefact.ActualVariants[index] == variant {
			return index
		}
	}
	return -1
}

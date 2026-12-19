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

package collection_adapters

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

const (
	// defaultMaxCollectionItems caps the item count for encoding and verification.
	defaultMaxCollectionItems = 100_000

	// defaultCollectionMaxBytes allows up to 1 GiB per blob by default to accommodate
	// embedded template trees.
	defaultCollectionMaxBytes int64 = 1 << 30

	// maxSlugBytes limits the length of a collection slug in bytes.
	maxSlugBytes = 1024

	// asciiControlMaxExclusive marks the first byte after the ASCII C0 control range.
	asciiControlMaxExclusive = 0x20

	// asciiDelete identifies the ASCII DEL character forbidden in slugs.
	asciiDelete = 0x7F

	// maxPooledASTScratchBytes limits the scratch space retained between collection encodes.
	maxPooledASTScratchBytes = 1024 * 1024

	// maxPooledCollectionBytes keeps builders for large blobs out of the pool.
	maxPooledCollectionBytes = 4 << 20

	// slugSeparator separates the path segments of a slug.
	slugSeparator = "/"
)

var (
	// errEmptyCollection is returned when EncodeCollection receives no items.
	errEmptyCollection = errors.New("cannot encode empty collection")

	// errEmptySlug is returned when an item lacks the slug used as its lookup key.
	errEmptySlug = errors.New("collection item has empty slug")

	// errDuplicateSlug is returned when two items share the same slug.
	errDuplicateSlug = errors.New("collection contains duplicate slug")

	// errTooManyItems is returned when an encode request exceeds the item limit.
	errTooManyItems = errors.New("collection exceeds maximum item count")

	// errInvalidSlug identifies an overlong or malformed slug.
	errInvalidSlug = errors.New("collection item slug is invalid")

	// errEmptyBlob is returned when a blob with no bytes is opened.
	errEmptyBlob = errors.New("cannot decode from empty blob")

	// ErrSchemaVersionMismatch identifies a blob whose schema differs from the reader's.
	ErrSchemaVersionMismatch = errors.New("collection schema version mismatch")

	// ErrCorruptBlob identifies a verification failure other than a schema mismatch.
	ErrCorruptBlob = errors.New("collection blob is truncated or corrupt")

	// staticCollectionDefault holds the limits registered for collection blobs.
	staticCollectionDefault = pwkframe.NewRootDefault(collection_pwk.SetStaticCollectionDefaultLimits,
		func() *wire.VerifyLimits { return CollectionLimits{}.verifyLimits() })

	// collectionEncodeOptions enables CRC32C checksums and rejects invalid UTF-8.
	collectionEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(true),
		wire.WithInvalidUTF8(wire.UTF8Reject),
	)

	// collectionRecordBuilderPool lends each encode a builder for exclusive use.
	collectionRecordBuilderPool = sync.Pool{
		New: func() any {
			return new(collectionRecordBuilder)
		},
	}
)

// CollectionLimits bounds the collections an encoder writes and opens.
//
// Zero or negative fields use the defaults.
type CollectionLimits struct {
	// MaxBytes limits the encoded collection size to 1 GiB by default.
	MaxBytes int64

	// MaxItems limits each collection to 100,000 items by default.
	MaxItems int
}

// verifyLimits builds Periwinkle verification limits that require a valid checksum and
// matching schema.
//
// Returns *wire.VerifyLimits which holds the limits, with zero or negative fields at
// their defaults.
func (l CollectionLimits) verifyLimits() *wire.VerifyLimits {
	normalised := l.normalised()
	return pwkframe.BuildOutputLimits(
		wire.WithMaxBytes(safeconv.Int64ToUint64(normalised.MaxBytes)),
		wire.WithMaxSliceLength(safeconv.IntToUint32(normalised.MaxItems)),
	)
}

// normalised replaces zero or negative fields with the defaults.
//
// Returns CollectionLimits which has every field set.
func (l CollectionLimits) normalised() CollectionLimits {
	if l.MaxBytes <= 0 {
		l.MaxBytes = defaultCollectionMaxBytes
	}
	if l.MaxItems <= 0 {
		l.MaxItems = defaultMaxCollectionItems
	}
	return l
}

// periwinkleCollection reads the items of a verified collection in place.
type periwinkleCollection struct {
	// view holds the verified collection and borrows its bytes from the blob.
	view collection_pwk.StaticCollectionView

	// firstRecord is the record index corresponding to item position zero.
	firstRecord uint32
}

var (
	_ collection_dto.EncodedCollection = (*periwinkleCollection)(nil)
)

// Len returns the number of items.
//
// Returns int which is the item count.
func (c *periwinkleCollection) Len() int {
	return c.view.ItemsLen()
}

// Item reads a collection entry by position.
//
// An index outside [0, Len()) causes a panic.
// MetadataErr reports any error decoding the item's metadata.
//
// Takes index (int) which selects the item in slug order.
//
// Returns collection_dto.EncodedCollectionItem which holds a copied slug, decoded
// metadata and borrowed template bytes.
func (c *periwinkleCollection) Item(index int) collection_dto.EncodedCollectionItem {
	item := c.view.ItemsAt(index)
	metadata, err := DecodeItemMetadata(item)
	return collection_dto.EncodedCollectionItem{
		Slug:        item.Slug(),
		Metadata:    metadata,
		MetadataErr: err,
		ContentAST:  nilIfEmpty(item.ContentAST()),
		ExcerptAST:  nilIfEmpty(item.ExcerptAST()),
	}
}

// Metadata decodes one item's metadata.
//
// An index outside [0, Len()) causes a panic.
//
// Takes index (int) which selects the item in slug order.
//
// Returns map[string]any which is the metadata, or nil when absent.
// Returns error when the metadata cannot be read.
func (c *periwinkleCollection) Metadata(index int) (map[string]any, error) {
	return DecodeItemMetadata(c.view.ItemsAt(index))
}

// ItemMetadata opens one item's metadata for direct conversion from the verified frame.
//
// An index outside [0, Len()) causes a panic.
//
// Takes index (int) which selects the item in slug order.
//
// Returns collection_dto.ItemMetadata which borrows the collection blob.
// Returns error which is always nil.
func (c *periwinkleCollection) ItemMetadata(index int) (collection_dto.ItemMetadata, error) {
	return viewItemMetadata{item: c.view.ItemsAt(index)}, nil
}

// Find looks up an item by slug.
//
// Takes slug (string) which is the item's lookup key.
//
// Returns int which is the item's position, or zero if no item matches.
// Returns bool which is true when an item has the slug.
func (c *periwinkleCollection) Find(slug string) (int, bool) {
	item, found := c.view.FindItems(slug)
	if !found {
		return 0, false
	}
	return int(item.RecordIndex() - c.firstRecord), true
}

// collectionRecordBuilder builds and encodes collection records.
//
// Each builder requires exclusive use. Records remain valid until the arena encodes or
// resets.
type collectionRecordBuilder struct {
	// astScratch receives each encoded AST frame before it is copied into the arena.
	astScratch []byte

	// arena hands out the item records and AST bytes and encodes the collection.
	arena collection_pwk.StaticCollectionBuilder
}

// encodeAST encodes a template AST and copies the frame into the arena.
//
// Takes ast (*ast_domain.TemplateAST) which is the template to encode, or nil.
//
// Returns []byte which holds the frame in the arena, or nil when ast is nil.
// Returns error when the AST cannot be encoded.
func (b *collectionRecordBuilder) encodeAST(ast *ast_domain.TemplateAST) ([]byte, error) {
	if ast == nil {
		return nil, nil
	}
	frame, err := ast_adapters.AppendAST(b.astScratch[:0], ast)
	if err != nil {
		return nil, err
	}
	b.astScratch = frame
	stored := b.arena.MakeBytes(len(frame))
	copy(stored, frame)
	return stored, nil
}

// encodeCollection builds the records of every item in the arena and encodes them.
//
// Takes items ([]collection_dto.ContentItem) which holds the validated items.
// Takes options (wire.EncodeOptions) which holds the checksum and limit settings.
//
// Returns []byte which is the encoded blob.
// Returns error which wraps errDuplicateSlug, or describes a metadata, AST or encoding
// failure.
func (b *collectionRecordBuilder) encodeCollection(items []collection_dto.ContentItem, options wire.EncodeOptions) ([]byte, error) {
	b.arena.Reset()
	root := b.arena.NewStaticCollection()
	root.Items = b.arena.MakeContentItems(len(items))
	for index := range items {
		if err := b.buildContentItemRecord(&root.Items[index], &items[index]); err != nil {
			b.arena.Reset()
			return nil, fmt.Errorf("encode item %q: %w", items[index].Slug, err)
		}
	}

	encoded, err := b.arena.EncodeWithOptions(nil, root, options)
	if err != nil {
		if errors.Is(err, wire.ErrUnsorted) {
			return nil, fmt.Errorf("%w: two items share a slug: %w", errDuplicateSlug, err)
		}
		return nil, fmt.Errorf("encoding collection: %w", err)
	}
	return encoded, nil
}

// buildContentItemRecord converts an item's metadata to an inline value and encodes its
// templates as AST frames.
//
// Takes record (*collection_pwk.ContentItem) which receives the record.
// Takes item (*collection_dto.ContentItem) which is the source content item.
//
// Returns error which wraps any failure during metadata or AST encoding.
func (b *collectionRecordBuilder) buildContentItemRecord(record *collection_pwk.ContentItem, item *collection_dto.ContentItem) error {
	metadata, err := encodeItemMetadata(item.Slug, item.Metadata)
	if err != nil {
		return err
	}
	record.Slug = item.Slug
	record.Metadata = metadata
	if record.ContentAST, err = b.encodeAST(item.ContentAST); err != nil {
		return fmt.Errorf("encode content AST: %w", err)
	}
	if record.ExcerptAST, err = b.encodeAST(item.ExcerptAST); err != nil {
		return fmt.Errorf("encode excerpt AST: %w", err)
	}
	return nil
}

// PeriwinkleEncoder encodes and opens collections by slug and supports concurrent use.
//
// Blobs are checked against the limits registered by ConfigureFrameLimits.
type PeriwinkleEncoder struct{}

// NewPeriwinkleEncoder constructs a PeriwinkleEncoder ready for use.
//
// Returns *PeriwinkleEncoder which can encode and open collection blobs.
func NewPeriwinkleEncoder() *PeriwinkleEncoder {
	return &PeriwinkleEncoder{}
}

// EncodeCollection writes a deterministic, checksummed blob in slug order.
//
// The encoder checks the item count and slug syntax before encoding records. It checks
// for duplicate slugs only after encoding each item's metadata and templates.
//
// Takes items ([]collection_dto.ContentItem) which the encoder leaves unchanged.
//
// Returns []byte which is the encoded blob.
// Returns error which is errEmptyCollection for no items or wraps errTooManyItems,
// errEmptySlug, errInvalidSlug, errDuplicateSlug or an encoding failure.
func (*PeriwinkleEncoder) EncodeCollection(items []collection_dto.ContentItem) ([]byte, error) {
	if len(items) == 0 {
		return nil, errEmptyCollection
	}
	if maxItems := staticCollectionDefault.Current().MaxSliceLength; uint64(len(items)) > uint64(maxItems) {
		return nil, fmt.Errorf("%w: got %d items, max %d", errTooManyItems, len(items), maxItems)
	}
	if err := validateSlugs(items); err != nil {
		return nil, err
	}

	builder, ok := collectionRecordBuilderPool.Get().(*collectionRecordBuilder)
	if !ok {
		builder = new(collectionRecordBuilder)
	}
	encoded, err := builder.encodeCollection(items, collectionEncodeOptions)
	if err == nil && cap(builder.astScratch) <= maxPooledASTScratchBytes && len(encoded) <= maxPooledCollectionBytes {
		builder.arena.Reset()
		collectionRecordBuilderPool.Put(builder)
	}
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

// OpenCollection verifies a blob once and reads its items in place.
//
// Keep blob unchanged while the returned collection or any item bytes are in use.
//
// Takes blob ([]byte) which is the encoded collection produced by EncodeCollection.
//
// Returns collection_dto.EncodedCollection which reads the items in slug order.
// Returns error which reports errEmptyBlob, ErrSchemaVersionMismatch for a different
// schema, or ErrCorruptBlob when it is truncated or fails verification.
func (*PeriwinkleEncoder) OpenCollection(blob []byte) (collection_dto.EncodedCollection, error) {
	if len(blob) == 0 {
		return nil, errEmptyBlob
	}

	view, err := pwkframe.OpenWithScratch(staticCollectionDefault, blob, collection_pwk.OpenStaticCollection)
	if err != nil {
		return nil, classifyOpenError(blob, err)
	}

	collection := &periwinkleCollection{view: view, firstRecord: 0}
	if view.ItemsLen() > 0 {
		collection.firstRecord = view.ItemsAt(0).RecordIndex()
	}
	return collection, nil
}

// ConfigureFrameLimits sets the limits for encoding and opening collection blobs.
//
// Readers and writers require a valid checksum and the exact schema fingerprint.
//
// Takes limits (CollectionLimits) which overrides the defaults for positive fields.
func ConfigureFrameLimits(limits CollectionLimits) {
	staticCollectionDefault.Set(limits.verifyLimits())
}

// CollectionVerifyLimits returns the current limits for opening collection blobs.
//
// Returns wire.VerifyLimits which is a copy the caller may change.
func CollectionVerifyLimits() wire.VerifyLimits {
	return staticCollectionDefault.Current()
}

// classifyOpenError checks for truncation before classifying a schema mismatch.
//
// Takes blob ([]byte) which is the blob that failed to open.
// Takes err (error) which is the verification failure from Periwinkle.
//
// Returns error which wraps err and either ErrSchemaVersionMismatch or ErrCorruptBlob.
func classifyOpenError(blob []byte, err error) error {
	switch {
	case pwkframe.IsTruncated(blob, err):
		return fmt.Errorf("%w: truncated: %w", ErrCorruptBlob, err)
	case pwkframe.IsSchemaMismatch(err):
		return fmt.Errorf("%w (recompile required): %w", ErrSchemaVersionMismatch, err)
	default:
		return fmt.Errorf("%w: %w", ErrCorruptBlob, err)
	}
}

// nilIfEmpty treats an empty byte slice as an absent field.
//
// Takes data ([]byte) which is the borrowed field.
//
// Returns []byte which is data, or nil when data is empty.
func nilIfEmpty(data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	return data
}

// validateSlugs checks for empty or malformed slugs in input order.
//
// Takes items ([]collection_dto.ContentItem) which is the item slice to validate.
//
// Returns error which wraps errEmptySlug or errInvalidSlug and names the item index.
func validateSlugs(items []collection_dto.ContentItem) error {
	for index := range items {
		if items[index].Slug == "" {
			return fmt.Errorf("%w: item index %d has ID %q", errEmptySlug, index, items[index].ID)
		}
		if err := validateSlug(items[index].Slug); err != nil {
			return fmt.Errorf("%w: item index %d (%q): %w", errInvalidSlug, index, items[index].Slug, err)
		}
	}
	return nil
}

// validateSlug checks a slug against maxSlugBytes and the collection path rules.
//
// Slugs must be valid UTF-8 without ASCII controls. Path segments must not be empty,
// "." or "..".
//
// Takes slug (string) which is the slug to validate.
//
// Returns error which describes the first rule the slug breaks.
func validateSlug(slug string) error {
	if len(slug) > maxSlugBytes {
		return fmt.Errorf("length %d exceeds cap %d", len(slug), maxSlugBytes)
	}
	if !utf8.ValidString(slug) {
		return errors.New("contains invalid UTF-8")
	}
	for index, r := range slug {
		if r < asciiControlMaxExclusive || r == asciiDelete {
			return fmt.Errorf("contains control character 0x%02X at offset %d", r, index)
		}
	}
	for segment := range strings.SplitSeq(slug, slugSeparator) {
		if segment == "" {
			return errors.New("contains empty path segment or begins or ends with /")
		}
		if segment == "." || segment == ".." {
			return fmt.Errorf("contains traversal segment %q", segment)
		}
	}
	return nil
}

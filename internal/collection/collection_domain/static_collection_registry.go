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

package collection_domain

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// logKeyCollection is the log attribute key for collection names.
	logKeyCollection = "collection"

	// errFmtGettingCollectionBlob is the format string used when a collection blob cannot be
	// retrieved from the registry.
	errFmtGettingCollectionBlob = "getting collection blob for %q: %w"

	// metadataKeyURL is the metadata key carrying the original URL of a collection item.
	// Read by metadataToContentItems so downstream navigation/sitemap builders can surface
	// the URL on ContentItem.URL.
	metadataKeyURL = "URL"

	// rootIndexSlug is the canonical slug for an index file at a collection root. Lookups
	// whose normalised path is empty resolve to this slug so requests like "/" or
	// "/<collection>/" reach the root index.
	rootIndexSlug = "index"

	// pathSeparator is the forward slash used in slug paths.
	pathSeparator = "/"

	// maxLookupSlugBytes caps the length of a runtime lookup key. Defends against
	// pathological URL captures from being used as map keys or log fields.
	maxLookupSlugBytes = 1024

	// logKeyItemIndex is the log attribute key for the position of an item inside a
	// collection blob.
	logKeyItemIndex = "item_index"
)

var (
	_ StaticCollectionRegistryPort = (*defaultStaticCollectionRegistry)(nil)

	// errSlugNotFound marks a lookup whose slug matches no item in the collection.
	errSlugNotFound = errors.New("slug not found in collection")

	_ ASTDecoderPort = (*defaultASTDecoder)(nil)

	// staticCollectionRegistry holds published static collection data.
	//
	// Registration publishes a new immutable map under writeMu. Readers load the published
	// map without locking.
	staticCollectionRegistry = struct {
		collections atomic.Pointer[map[string]*staticCollectionData]
		encoder     atomic.Pointer[CollectionEncoderPort]
		generation  atomic.Uint64
		writeMu     sync.Mutex
	}{}
)

// cachedAST holds read-only content and excerpt trees shared by concurrent renderers.
//
// Releasing a rendered page frees only its own nodes, leaving the cached trees intact.
type cachedAST struct {
	// content holds the decoded main content AST for the item.
	content *ast_domain.TemplateAST

	// excerpt holds the decoded excerpt AST for the item, or nil if absent.
	excerpt *ast_domain.TemplateAST
}

// staticCollectionData retains a collection blob and caches its index, metadata and ASTs
// on demand.
type staticCollectionData struct {
	// navigation caches trees by collection generation and configuration.
	navigation sync.Map

	// astCache stores decoded content and excerpt trees by slug.
	astCache sync.Map

	// opened holds the result published by openOnce and must be read through open.
	opened *openedStaticCollection

	// name identifies the collection in logs and navigation cache keys.
	name string

	// blob retains the immutable bytes borrowed by the collection's items.
	blob []byte

	// allItemsPointer identifies the backing array of this generation's metadata slice.
	allItemsPointer atomic.Uintptr

	// allItemsLen distinguishes the full slice from a shorter slice with the same start.
	allItemsLen atomic.Int64

	// generation uniquely identifies this registration of name.
	generation uint64

	// openOnce guards the single open of blob.
	openOnce sync.Once
}

// open verifies the collection once and caches either the index or the failure.
//
// Returns *openedStaticCollection which holds the index or the verification failure in
// openErr.
func (data *staticCollectionData) open(ctx context.Context) *openedStaticCollection {
	data.openOnce.Do(func() {
		data.opened = openStaticCollection(ctx, collectionEncoder(), data.name, data.blob)
	})
	return data.opened
}

// allItemsSlice builds a shared metadata slice on first use and records its identity for
// navigation lookups.
//
// Returns []map[string]any which is the same slice on every call.
// Returns error when the collection blob could not be opened.
func (data *staticCollectionData) allItemsSlice(ctx context.Context) ([]map[string]any, error) {
	opened := data.open(ctx)
	if opened.openErr != nil {
		return nil, fmt.Errorf("opening collection %q: %w", data.name, opened.openErr)
	}
	opened.allItemsOnce.Do(func() {
		opened.allItems = collectUsableMetadata(ctx, opened)
		if pointer := sliceDataPointer(opened.allItems); pointer != 0 {
			data.allItemsLen.Store(int64(len(opened.allItems)))
			data.allItemsPointer.Store(pointer)
		}
	})
	return opened.allItems, nil
}

// openedStaticCollection reads verified items in place and caches decoded metadata on
// demand.
type openedStaticCollection struct {
	// openErr records the verification failure reported by subsequent item lookups.
	openErr error

	// items reads the verified collection in slug order and borrows the blob's bytes.
	items collection_dto.EncodedCollection

	// metadata caches the decoded map or error at each item index, or nil before lookup.
	metadata []atomic.Pointer[itemMetadata]

	// allItems holds the metadata of every usable item in slug order.
	allItems []map[string]any

	// allItemsOnce guards the single build of allItems.
	allItemsOnce sync.Once
}

// metadataAt caches the metadata for an item on first lookup.
//
// Several callers may decode the same item concurrently. All receive the first
// published result. An index outside the collection causes a panic.
//
// Takes index (int) which is the position of the item in items.
//
// Returns *itemMetadata which holds the shared metadata or decode error.
func (opened *openedStaticCollection) metadataAt(ctx context.Context, index int) *itemMetadata {
	slot := &opened.metadata[index]
	if published := slot.Load(); published != nil {
		return published
	}
	item := opened.items.Item(index)
	decoded := decodeItemMetadata(ctx, index, &item)
	if slot.CompareAndSwap(nil, decoded) {
		return decoded
	}
	return slot.Load()
}

// itemMetadata is the memoised outcome of decoding one item's metadata.
type itemMetadata struct {
	// metadata holds the shared map, which is empty for a usable item without metadata.
	metadata map[string]any

	// err is the metadata decode failure a lookup reports, or nil.
	err error

	// usable reports whether bulk results and navigation include this item.
	usable bool
}

// defaultStaticCollectionRegistry reads static items from the package registry.
type defaultStaticCollectionRegistry struct {
	// astDecoder decodes AST bytes into AST nodes.
	astDecoder ASTDecoderPort
}

// Register implements StaticCollectionRegistryPort.
//
// Takes collectionName (string) which identifies the collection to register.
// Takes data ([]byte) which contains the collection content.
func (*defaultStaticCollectionRegistry) Register(ctx context.Context, collectionName string, data []byte) {
	RegisterStaticCollectionBlob(ctx, collectionName, data)
}

// GetItem looks up a static collection item by slug.
//
// Takes collectionName (string) which identifies the collection to search.
// Takes slug (string) which identifies the item within the collection.
//
// Returns *CollectionItemResult which holds shared, read-only metadata and ASTs.
// Returns error when the collection or item is missing or decoding fails.
func (r *defaultStaticCollectionRegistry) GetItem(ctx context.Context, collectionName, slug string) (*CollectionItemResult, error) {
	data, err := getCollectionData(collectionName)
	if err != nil {
		return nil, fmt.Errorf(errFmtGettingCollectionBlob, collectionName, err)
	}

	metadata, contentAST, excerptAST, err := getItemFromData(ctx, r.astDecoder, data, collectionName, slug)
	if err != nil {
		return nil, fmt.Errorf("getting item from collection %q at slug %q: %w", collectionName, slug, err)
	}

	_, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "GetItem: item found successfully",
		logger_domain.String(logKeyCollection, collectionName),
		logger_domain.String(logKeySlug, slug))

	return &CollectionItemResult{
		Metadata:   metadata,
		ContentAST: contentAST,
		ExcerptAST: excerptAST,
	}, nil
}

// GetAllItems returns metadata for usable items in slug order.
//
// Takes collectionName (string) which identifies the collection to retrieve.
//
// Returns []map[string]any which shares the registry's read-only slice and maps.
// Returns error when the collection is missing or its blob cannot be opened.
func (*defaultStaticCollectionRegistry) GetAllItems(ctx context.Context, collectionName string) ([]map[string]any, error) {
	return GetStaticCollectionItems(ctx, collectionName)
}

// Has reports whether a static collection is registered with the given name. Implements
// StaticCollectionRegistryPort.
//
// Takes collectionName (string) which is the name of the collection to check.
//
// Returns bool which is true if the collection exists, false otherwise.
func (*defaultStaticCollectionRegistry) Has(collectionName string) bool {
	return HasStaticCollection(collectionName)
}

// List copies collection names from one registry snapshot during concurrent registration.
//
// Returns []string which contains the names in one registry snapshot.
func (*defaultStaticCollectionRegistry) List() []string {
	return listStaticCollectionNames(loadStaticCollections())
}

// defaultASTDecoder implements ASTDecoderPort using the ast_adapters package.
type defaultASTDecoder struct{}

// Decode implements ASTDecoderPort.
//
// Takes data ([]byte) which contains the encoded AST representation.
//
// Returns *ast_domain.TemplateAST which is the decoded template AST.
// Returns error when the data cannot be decoded.
func (*defaultASTDecoder) Decode(ctx context.Context, data []byte) (*ast_domain.TemplateAST, error) {
	return ast_adapters.DecodeAST(ctx, data)
}

// DecodeForRender implements ASTDecoderPort.
//
// Takes data ([]byte) which contains the encoded AST representation.
//
// Returns *ast_domain.TemplateAST which is the decoded template AST with location and
// range fields omitted.
// Returns error when the data cannot be decoded.
func (*defaultASTDecoder) DecodeForRender(ctx context.Context, data []byte) (*ast_domain.TemplateAST, error) {
	return ast_adapters.DecodeASTForRender(ctx, data)
}

// CollectionItemResult holds the data for a single collection item.
type CollectionItemResult struct {
	// Metadata holds the key-value pairs of the collection item's front matter.
	Metadata map[string]any

	// ContentAST is the parsed template AST for the item's main content.
	ContentAST *ast_domain.TemplateAST

	// ExcerptAST is the parsed template AST for the item excerpt; nil if no excerpt.
	ExcerptAST *ast_domain.TemplateAST
}

// navigationConfigKey identifies a unique navigation configuration and collection
// generation for use as a sync.Map key.
type navigationConfigKey struct {
	// collection is the registered collection name.
	collection string

	// locale is the locale filter for navigation building.
	locale string

	// generation identifies the specific registration of collection.
	generation uint64

	// defaultOrder is the fallback sort order when items lack an explicit weight.
	defaultOrder int

	// includeHidden controls whether hidden items appear in the tree.
	includeHidden bool

	// groupBySection controls whether items are grouped by section heading.
	groupBySection bool
}

// NewDefaultStaticCollectionRegistry creates a registry with the default AST decoder.
//
// Returns StaticCollectionRegistryPort which shares the package registry.
func NewDefaultStaticCollectionRegistry() StaticCollectionRegistryPort {
	return &defaultStaticCollectionRegistry{
		astDecoder: &defaultASTDecoder{},
	}
}

// NewDefaultASTDecoder creates an ASTDecoderPort using the standard AST adapters.
//
// Returns ASTDecoderPort which is the default decoder ready for use.
func NewDefaultASTDecoder() ASTDecoderPort {
	return &defaultASTDecoder{}
}

// RegisterStaticCollectionBlob registers a collection without copying or decoding its
// bytes.
//
// Keep data unchanged while the collection or its items are in use. The first lookup
// verifies the blob. If verification fails, subsequent bulk and individual lookups report
// the error.
//
// Takes collectionName (string) which identifies the collection.
// Takes data ([]byte) which holds the encoded collection.
//
// Concurrency: Writers are serialised. Readers see a consistent snapshot without waiting
// for writers.
func RegisterStaticCollectionBlob(ctx context.Context, collectionName string, data []byte) {
	ctx, l := logger_domain.From(ctx, log)

	collData := newStaticCollectionData(collectionName, data)

	staticCollectionRegistry.writeMu.Lock()
	current := loadStaticCollections()
	next := make(map[string]*staticCollectionData, len(current)+1)
	maps.Copy(next, current)
	next[collectionName] = collData
	staticCollectionRegistry.collections.Store(&next)
	staticCollectionRegistry.writeMu.Unlock()

	l.Internal(ctx, "Static collection blob registered",
		logger_domain.String(logKeyCollection, collectionName),
		logger_domain.Int("blob_size", len(data)))
}

// GetStaticCollectionItem finds a static collection item by slug.
//
// Treat the returned metadata and ASTs as read-only. Bulk and individual lookups share
// metadata maps. Concurrent first lookups may decode separate copies of the trees.
//
// A blob verification error takes precedence over an overlong slug.
//
// Takes collectionName (string) which is the collection identifier.
// Takes slug (string) which identifies the item within the collection.
//
// Returns metadata (map[string]any) which is empty for a usable item without metadata.
// Returns contentAST (*ast_domain.TemplateAST) which holds the body, or nil if absent.
// Returns excerptAST (*ast_domain.TemplateAST) which is the decoded excerpt AST, or nil
// if not present.
// Returns err (error) when the collection or slug is not found, or the blob or the item
// cannot be decoded.
func GetStaticCollectionItem(ctx context.Context, collectionName, slug string) (metadata map[string]any, contentAST *ast_domain.TemplateAST, excerptAST *ast_domain.TemplateAST, err error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "GetStaticCollectionItem called",
		logger_domain.String(logKeyCollection, collectionName),
		logger_domain.String(logKeySlug, slug))

	data, err := getCollectionData(collectionName)
	if err != nil {
		l.Error(ctx, "Failed to get collection data",
			logger_domain.String(logKeyCollection, collectionName),
			logger_domain.Error(err))
		return nil, nil, nil, fmt.Errorf(errFmtGettingCollectionBlob, collectionName, err)
	}

	metadata, contentAST, excerptAST, err = getItemFromData(
		ctx, &defaultASTDecoder{}, data, collectionName, slug)
	if err != nil {
		return nil, nil, nil, err
	}

	l.Trace(ctx, "GetStaticCollectionItem: item found successfully",
		logger_domain.String(logKeyCollection, collectionName),
		logger_domain.String(logKeySlug, slug))

	return metadata, contentAST, excerptAST, nil
}

// LookupStaticCollectionItem finds stored metadata by slug without decoding the ASTs.
//
// An overlong slug takes precedence over a blob verification error.
//
// Takes collectionName (string) which is the collection identifier.
// Takes slug (string) which identifies the item within the collection.
//
// Returns collection_dto.ItemMetadata which may borrow the registered blob.
// Returns error which wraps errSlugNotFound for an overlong or unknown slug, or
// describes why the collection or metadata could not be read.
func LookupStaticCollectionItem(ctx context.Context, collectionName, slug string) (collection_dto.ItemMetadata, error) {
	data, err := getCollectionData(collectionName)
	if err != nil {
		return nil, fmt.Errorf(errFmtGettingCollectionBlob, collectionName, err)
	}

	opened := data.open(ctx)
	normalisedSlug, ok := normaliseLookupSlug(slug)
	if !ok {
		return nil, fmt.Errorf("finding item in collection %q: %w: slug length %d exceeds cap %d",
			collectionName, errSlugNotFound, len(slug), maxLookupSlugBytes)
	}

	index, err := lookupItemIndex(ctx, opened, collectionName, normalisedSlug)
	if err != nil {
		return nil, err
	}

	metadata, err := opened.items.ItemMetadata(index)
	if err != nil {
		return nil, fmt.Errorf("reading metadata for item %q in collection %q: %w", normalisedSlug, collectionName, err)
	}
	return metadata, nil
}

// GetStaticCollectionItems returns metadata for usable items in slug order.
//
// Calls share a read-only slice and its maps. Items with unreadable metadata or empty
// or invalid UTF-8 slugs are skipped. Missing metadata yields an empty map.
//
// Takes collectionName (string) which identifies the collection to retrieve.
//
// Returns []map[string]any which contains one map per usable item.
// Returns error when the collection is not found or its blob cannot be opened.
func GetStaticCollectionItems(ctx context.Context, collectionName string) ([]map[string]any, error) {
	data, err := getCollectionData(collectionName)
	if err != nil {
		return nil, fmt.Errorf(errFmtGettingCollectionBlob, collectionName, err)
	}

	return data.allItemsSlice(ctx)
}

// GetStaticCollectionNavigation reuses a navigation tree for each collection and
// configuration.
//
// Lookups that overlap before the first tree is cached may build separate trees.
//
// Takes collectionName (string) which identifies the collection.
// Takes config (collection_dto.NavigationConfig) which controls tree building.
//
// Returns *collection_dto.NavigationGroups which holds the shared navigation trees.
// Returns error when the collection is not found or its blob cannot be opened.
func GetStaticCollectionNavigation(
	ctx context.Context,
	collectionName string,
	config collection_dto.NavigationConfig,
) (*collection_dto.NavigationGroups, error) {
	data, err := getCollectionData(collectionName)
	if err != nil {
		return nil, fmt.Errorf(errFmtGettingCollectionBlob, collectionName, err)
	}

	return getOrBuildNavigation(ctx, data, config)
}

// TryGetCachedNavigation finds or builds navigation for a registered metadata slice.
//
// Only a full, non-empty slice from the current registration matches. A copy or
// shorter slice requires the caller to build its own navigation.
//
// Takes items ([]map[string]any) which is the metadata slice to identify.
// Takes config (collection_dto.NavigationConfig) which controls tree building.
//
// Returns *collection_dto.NavigationGroups which is the cached tree, or nil.
// Returns bool which reports whether the registry supplied the tree.
func TryGetCachedNavigation(
	ctx context.Context,
	items []map[string]any,
	config collection_dto.NavigationConfig,
) (*collection_dto.NavigationGroups, bool) {
	ptr := sliceDataPointer(items)
	if ptr == 0 {
		return nil, false
	}
	itemCount := int64(len(items))
	for _, data := range loadStaticCollections() {
		if data.allItemsPointer.Load() == ptr && data.allItemsLen.Load() == itemCount {
			groups, err := getOrBuildNavigation(ctx, data, config)
			if err != nil {
				return nil, false
			}
			return groups, true
		}
	}
	return nil, false
}

// HasStaticCollection checks a registry snapshot for a static collection during
// concurrent registration.
//
// Takes collectionName (string) which is the collection identifier.
//
// Returns bool which reports whether the collection is registered.
func HasStaticCollection(collectionName string) bool {
	_, exists := loadStaticCollections()[collectionName]
	return exists
}

// ConfigureStaticCollectionLimits sets the limits for static and hybrid collection blobs.
//
// The next lookup verifies each blob under the new limits, even if the registry
// opened the blob earlier.
//
// Takes limits (collection_adapters.CollectionLimits) which overrides the defaults
// for positive fields.
//
// Concurrency: Registration waits for the update. Concurrent lookups may see either
// the previous or the new collection.
func ConfigureStaticCollectionLimits(limits collection_adapters.CollectionLimits) {
	staticCollectionRegistry.writeMu.Lock()
	defer staticCollectionRegistry.writeMu.Unlock()

	collection_adapters.ConfigureFrameLimits(limits)

	current := loadStaticCollections()
	if len(current) > 0 {
		next := make(map[string]*staticCollectionData, len(current))
		for name, data := range current {
			next[name] = newStaticCollectionData(name, data.blob)
		}
		staticCollectionRegistry.collections.Store(&next)
	}
	openedHybridBlobs.clear()
}

// ResetStaticCollectionRegistry clears all registered collections and cached data for
// tests.
//
// Concurrency: Do not reset the registry during other registry operations.
func ResetStaticCollectionRegistry() {
	staticCollectionRegistry.writeMu.Lock()
	defer staticCollectionRegistry.writeMu.Unlock()
	staticCollectionRegistry.collections.Store(nil)
}

// openStaticCollection verifies a blob once and reads its items in place without decoding
// metadata or ASTs.
//
// Takes encoder (CollectionEncoderPort) which verifies and reads the blob.
// Takes collectionName (string) which identifies the collection for logging.
// Takes blob ([]byte) which contains the encoded collection data.
//
// Returns *openedStaticCollection which reads the items, or only openErr when the blob
// cannot be read.
func openStaticCollection(
	ctx context.Context,
	encoder CollectionEncoderPort,
	collectionName string,
	blob []byte,
) *openedStaticCollection {
	_, l := logger_domain.From(ctx, log)

	items, err := encoder.OpenCollection(blob)
	if err != nil {
		l.Error(ctx, describeDecodeFailure(err),
			logger_domain.String(logKeyCollection, collectionName),
			logger_domain.Error(err))
		return &openedStaticCollection{
			openErr:      err,
			items:        nil,
			metadata:     nil,
			allItems:     nil,
			allItemsOnce: sync.Once{},
		}
	}

	l.Internal(ctx, "Static collection blob opened",
		logger_domain.String(logKeyCollection, collectionName),
		logger_domain.Int("items", items.Len()))

	return &openedStaticCollection{
		items:        items,
		metadata:     make([]atomic.Pointer[itemMetadata], items.Len()),
		openErr:      nil,
		allItems:     nil,
		allItemsOnce: sync.Once{},
	}
}

// collectUsableMetadata gathers shared metadata maps in slug order.
//
// Takes opened (*openedStaticCollection) which contains the verified items or the open
// error.
//
// Returns []map[string]any which holds the shared metadata maps, or nil when the blob
// could not be opened.
func collectUsableMetadata(ctx context.Context, opened *openedStaticCollection) []map[string]any {
	if opened.openErr != nil {
		return nil
	}
	items := make([]map[string]any, 0, opened.items.Len())
	for index := range opened.items.Len() {
		entry := opened.metadataAt(ctx, index)
		if !entry.usable {
			continue
		}
		items = append(items, entry.metadata)
	}
	return items
}

// decodeItemMetadata decodes metadata and checks whether an item belongs in bulk results.
//
// Empty or invalid UTF-8 slugs and unreadable metadata exclude an item from navigation
// and bulk results. Usable items without metadata share an empty map across lookups.
// Individual lookups report malformed metadata as an error.
//
// Takes index (int) which is the position of the item, for logging.
// Takes item (*collection_dto.EncodedCollectionItem) which is the item to decode.
//
// Returns *itemMetadata which holds the metadata or error and marks usable items.
func decodeItemMetadata(ctx context.Context, index int, item *collection_dto.EncodedCollectionItem) *itemMetadata {
	_, l := logger_domain.From(ctx, log)

	slugUsable := true
	if item.Slug == "" {
		l.Warn(ctx, "Skipping collection item: empty slug",
			logger_domain.Int(logKeyItemIndex, index))
		slugUsable = false
	} else if !utf8.ValidString(item.Slug) {
		l.Warn(ctx, "Skipping collection item: slug is not valid UTF-8",
			logger_domain.Int(logKeyItemIndex, index))
		slugUsable = false
	}

	if slugUsable && item.MetadataErr == nil {
		metadata := item.Metadata
		if metadata == nil {
			metadata = make(map[string]any)
		}
		return &itemMetadata{metadata: metadata, err: nil, usable: true}
	}
	if slugUsable {
		l.Warn(ctx, "Skipping collection item: metadata could not be decoded",
			logger_domain.Int(logKeyItemIndex, index),
			logger_domain.Error(item.MetadataErr))
	}
	return unusableItemMetadata(item)
}

// unusableItemMetadata builds the lookup outcome of an item that is left out of the
// all-items slice.
//
// Takes item (*collection_dto.EncodedCollectionItem) which is the unusable item.
//
// Returns *itemMetadata which reports the decode failure for unreadable metadata, nil
// metadata for an item without any, and the decoded metadata otherwise.
func unusableItemMetadata(item *collection_dto.EncodedCollectionItem) *itemMetadata {
	if item.MetadataErr != nil {
		return &itemMetadata{metadata: nil, err: item.MetadataErr, usable: false}
	}
	if len(item.Metadata) == 0 {
		return &itemMetadata{}
	}
	return &itemMetadata{metadata: item.Metadata, err: nil, usable: false}
}

// describeDecodeFailure distinguishes schema mismatches from corrupt or truncated blobs.
//
// Takes err (error) which is the non-nil error returned by OpenCollection.
//
// Returns string which is the warning message to log.
func describeDecodeFailure(err error) string {
	if errors.Is(err, collection_adapters.ErrSchemaVersionMismatch) {
		return "Skipping collection blob: schema version mismatch (recompile required)"
	}
	return "Skipping collection blob: truncated or corrupt"
}

// getItemFromData looks up an item by slug and caches its metadata and decoded ASTs.
//
// Takes decoder (ASTDecoderPort) which decodes AST bytes.
// Takes data (*staticCollectionData) which holds the collection.
// Takes collectionName (string) which identifies the collection for logging.
// Takes slug (string) which identifies the item to look up.
//
// Returns metadata (map[string]any) which is the memoised metadata.
// Returns contentAST (*ast_domain.TemplateAST) which is the decoded content.
// Returns excerptAST (*ast_domain.TemplateAST) which is the decoded excerpt.
// Returns err (error) when the item cannot be found, or when its metadata or ASTs cannot
// be decoded.
func getItemFromData(
	ctx context.Context,
	decoder ASTDecoderPort,
	data *staticCollectionData,
	collectionName, slug string,
) (metadata map[string]any, contentAST *ast_domain.TemplateAST, excerptAST *ast_domain.TemplateAST, err error) {
	opened := data.open(ctx)
	normalisedSlug, ok := normaliseLookupSlug(slug)
	if !ok {
		if opened.openErr != nil {
			return nil, nil, nil, fmt.Errorf("finding item in collection %q: %w", collectionName, opened.openErr)
		}
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Rejecting overlong collection lookup slug",
			logger_domain.String(logKeyCollection, collectionName),
			logger_domain.Int("slug_bytes", len(slug)),
			logger_domain.Int("max_slug_bytes", maxLookupSlugBytes))
		return nil, nil, nil, fmt.Errorf("finding item in collection %q: %w: slug length %d exceeds cap %d",
			collectionName, errSlugNotFound, len(slug), maxLookupSlugBytes)
	}
	slug = normalisedSlug

	index, err := lookupItemIndex(ctx, opened, collectionName, slug)
	if err != nil {
		return nil, nil, nil, err
	}

	metadata, err = resolveMetadata(ctx, opened, index, collectionName, slug)
	if err != nil {
		return nil, nil, nil, err
	}

	if value, ok := data.astCache.Load(slug); ok {
		if cached, valid := value.(*cachedAST); valid {
			return metadata, cached.content, cached.excerpt, nil
		}
	}

	item := opened.items.Item(index)
	content, excerpt, err := decodeASTPair(ctx, decoder, item.ContentAST, item.ExcerptAST)
	if err != nil {
		return nil, nil, nil, err
	}

	data.astCache.Store(slug, &cachedAST{content: content, excerpt: excerpt})

	return metadata, content, excerpt, nil
}

// normaliseLookupSlug removes one leading and one trailing slash from a lookup key.
//
// An empty key resolves to rootIndexSlug. Keys longer than maxLookupSlugBytes are
// rejected without slicing mid-rune so overlong lookups cannot collide with valid slugs.
//
// Takes slug (string) which is the raw lookup key from the request.
//
// Returns string which is the normalised slug ready for item lookups.
// Returns bool which is false when the slug exceeds maxLookupSlugBytes.
func normaliseLookupSlug(slug string) (string, bool) {
	slug = strings.TrimPrefix(slug, pathSeparator)
	slug = strings.TrimSuffix(slug, pathSeparator)
	if slug == "" {
		return rootIndexSlug, true
	}
	if len(slug) > maxLookupSlugBytes {
		return "", false
	}
	return slug, true
}

// resolveMetadata returns cached metadata or the same decode error on each lookup.
//
// Takes opened (*openedStaticCollection) which holds the item.
// Takes index (int) which is the position of the item, from lookupItemIndex.
// Takes collectionName (string) which identifies the collection for logging and errors.
// Takes slug (string) which identifies the item for logging and errors.
//
// Returns map[string]any which is empty for a usable item without metadata.
// Returns error when the item metadata cannot be decoded.
func resolveMetadata(
	ctx context.Context,
	opened *openedStaticCollection,
	index int,
	collectionName, slug string,
) (map[string]any, error) {
	entry := opened.metadataAt(ctx, index)
	if entry.err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Collection item metadata is corrupt",
			logger_domain.String(logKeyCollection, collectionName),
			logger_domain.String(logKeySlug, slug),
			logger_domain.Error(entry.err))
		return nil, fmt.Errorf("decoding metadata for item %q in collection %q: %w", slug, collectionName, entry.err)
	}
	return entry.metadata, nil
}

// decodeASTPair decodes content and excerpt AST byte slices into their respective
// TemplateAST structures.
//
// Takes decoder (ASTDecoderPort) which decodes AST bytes.
// Takes contentBytes ([]byte) which contains the encoded content AST.
// Takes excerptBytes ([]byte) which contains the encoded excerpt AST.
//
// Returns *ast_domain.TemplateAST which is the decoded content AST.
// Returns *ast_domain.TemplateAST which is the decoded excerpt AST.
// Returns error when decoding either AST fails.
func decodeASTPair(ctx context.Context, decoder ASTDecoderPort, contentBytes, excerptBytes []byte) (contentAST *ast_domain.TemplateAST, excerptAST *ast_domain.TemplateAST, err error) {
	if len(contentBytes) > 0 {
		contentAST, err = decoder.DecodeForRender(ctx, contentBytes)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to decode content AST: %w", err)
		}
	}

	if len(excerptBytes) > 0 {
		excerptAST, err = decoder.DecodeForRender(ctx, excerptBytes)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to decode excerpt AST: %w", err)
		}
	}

	return contentAST, excerptAST, nil
}

// getCollectionData retrieves the registered data for a named collection.
//
// Lookups use a published registry snapshot and can run concurrently with registration.
//
// Takes collectionName (string) which identifies the collection to retrieve.
//
// Returns *staticCollectionData which contains the blob and the data derived from it.
// Returns error when the collection name is not found in the registry.
func getCollectionData(collectionName string) (*staticCollectionData, error) {
	collections := loadStaticCollections()
	data, exists := collections[collectionName]
	if !exists {
		return nil, fmt.Errorf("static collection %q not found; available collections: %v",
			collectionName, listStaticCollectionNames(collections))
	}

	return data, nil
}

// lookupItemIndex finds the position of an item by slug with a binary search over the
// sorted items.
//
// Takes opened (*openedStaticCollection) which holds the items.
// Takes collectionName (string) which identifies the collection for logging and errors.
// Takes slug (string) which is the item identifier to look up.
//
// Returns int which is the position of the item in opened.items.
// Returns error which wraps the open error when the blob could not be read, or
// errSlugNotFound when no item has the slug.
func lookupItemIndex(
	ctx context.Context,
	opened *openedStaticCollection,
	collectionName, slug string,
) (int, error) {
	if opened.openErr != nil {
		return 0, fmt.Errorf("finding item %q in collection %q: %w", slug, collectionName, opened.openErr)
	}

	index, found := opened.items.Find(slug)
	if !found {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "lookupItemIndex: item not found",
			logger_domain.String(logKeyCollection, collectionName),
			logger_domain.String(logKeySlug, slug))
		return 0, fmt.Errorf("finding item %q in collection %q: %w",
			slug, collectionName, errSlugNotFound)
	}
	return index, nil
}

// getOrBuildNavigation builds and reuses a navigation tree for each collection generation
// and configuration.
//
// Takes data (*staticCollectionData) which holds the collection.
// Takes config (collection_dto.NavigationConfig) which controls tree building.
//
// Returns *collection_dto.NavigationGroups which contains the navigation trees.
// Returns error when the collection blob cannot be opened.
func getOrBuildNavigation(
	ctx context.Context,
	data *staticCollectionData,
	config collection_dto.NavigationConfig,
) (*collection_dto.NavigationGroups, error) {
	key := navigationConfigKey{
		collection:     data.name,
		generation:     data.generation,
		locale:         config.Locale,
		defaultOrder:   config.DefaultOrder,
		includeHidden:  config.IncludeHidden,
		groupBySection: config.GroupBySection,
	}

	if value, ok := data.navigation.Load(key); ok {
		if groups, valid := value.(*collection_dto.NavigationGroups); valid {
			return groups, nil
		}
	}

	items, err := data.allItemsSlice(ctx)
	if err != nil {
		return nil, err
	}
	contentItems := metadataToContentItems(items)
	builder := NewNavigationBuilder()
	groups := builder.BuildNavigationGroups(ctx, contentItems, config)

	data.navigation.Store(key, groups)
	return groups, nil
}

// metadataToContentItems converts decoded metadata maps into ContentItem structs suitable
// for the NavigationBuilder.
//
// Takes items ([]map[string]any) which contains the decoded metadata.
//
// Returns []collection_dto.ContentItem which holds the content items.
func metadataToContentItems(items []map[string]any) []collection_dto.ContentItem {
	contentItems := make([]collection_dto.ContentItem, 0, len(items))
	for _, metadata := range items {
		item := collection_dto.ContentItem{}
		item.Metadata = metadata
		if id, ok := metadata["ID"].(string); ok {
			item.ID = id
		}
		if slug, ok := metadata["Slug"].(string); ok {
			item.Slug = slug
		}
		if locale, ok := metadata["Locale"].(string); ok {
			item.Locale = locale
		}
		if url, ok := metadata[metadataKeyURL].(string); ok {
			item.URL = url
		}
		contentItems = append(contentItems, item)
	}
	return contentItems
}

// listStaticCollectionNames returns the names of the given static collections.
//
// Takes collections (map[string]*staticCollectionData) which is a published registry
// snapshot.
//
// Returns []string which contains the names of all static collections.
func listStaticCollectionNames(collections map[string]*staticCollectionData) []string {
	names := make([]string, 0, len(collections))
	for name := range collections {
		names = append(names, name)
	}
	return names
}

// loadStaticCollections returns the published registry snapshot. The map must not be
// changed by callers.
//
// Returns map[string]*staticCollectionData which maps collection names to their data, or
// nil when nothing is registered.
func loadStaticCollections() map[string]*staticCollectionData {
	if collections := staticCollectionRegistry.collections.Load(); collections != nil {
		return *collections
	}
	return nil
}

// newStaticCollectionData creates an unopened registration of a collection blob with a
// fresh generation.
//
// Takes name (string) which identifies the collection.
// Takes blob ([]byte) which holds the encoded collection.
//
// Returns *staticCollectionData which opens blob on first lookup.
func newStaticCollectionData(name string, blob []byte) *staticCollectionData {
	return &staticCollectionData{
		name:            name,
		blob:            blob,
		generation:      staticCollectionRegistry.generation.Add(1),
		navigation:      sync.Map{},
		astCache:        sync.Map{},
		opened:          nil,
		openOnce:        sync.Once{},
		allItemsPointer: atomic.Uintptr{},
		allItemsLen:     atomic.Int64{},
	}
}

// collectionEncoder returns the encoder for new collection lookups, installing the
// Periwinkle encoder on first use when no encoder has been set.
//
// Returns CollectionEncoderPort which is the configured encoder.
func collectionEncoder() CollectionEncoderPort {
	if encoder := staticCollectionRegistry.encoder.Load(); encoder != nil {
		return *encoder
	}
	var fallback CollectionEncoderPort = collection_adapters.NewPeriwinkleEncoder()
	staticCollectionRegistry.encoder.CompareAndSwap(nil, &fallback)
	return *staticCollectionRegistry.encoder.Load()
}

// setCollectionEncoder selects the encoder for subsequent opens.
//
// Takes encoder (CollectionEncoderPort) which replaces the current encoder.
func setCollectionEncoder(encoder CollectionEncoderPort) {
	staticCollectionRegistry.encoder.Store(&encoder)
}

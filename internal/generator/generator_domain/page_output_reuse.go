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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// DefaultMaxPageOutputRecords bounds the page outputs a ledger keeps by default.
	DefaultMaxPageOutputRecords = 65536
)

var (
	// errReusedPageOutputChanged rejects a commit whose reused file changed or could not be
	// verified.
	errReusedPageOutputChanged = errors.New("a reused page output changed on disk before the commit")

	// errNoPageOutputStore reports page output reuse constructed without a store.
	errNoPageOutputStore = errors.New("page output reuse needs a store")

	// errNoBuildIdentity reports page output reuse constructed without a piko build
	// identity, which every key must carry.
	errNoBuildIdentity = errors.New("page output reuse needs a piko build identity")

	// errInvalidPageOutputLimit reports a non-positive record limit.
	errInvalidPageOutputLimit = errors.New("page output record limit must be positive")

	// errOutputReuseOutsideItsOrigins reports page output reuse wired into an origin other
	// than production or interpreted development.
	errOutputReuseOutsideItsOrigins = errors.New("page output reuse is only available to production and interpreted builds")

	// errPageOutputNotAsStaged reports a committed page output whose file does not hold the
	// staged content, so it is not recorded.
	errPageOutputNotAsStaged = errors.New("a committed page output does not hold the staged content")
)

// PageOutputReuse selects whether to regenerate pages or reuse their committed outputs.
//
// Reuse requires a matching page key and matching size, modification time and content
// hash for every generated file. A missing or invalid ledger forces regeneration. Each
// committed generation replaces the ledger. Multiple builds may use the same ledger
// concurrently.
type PageOutputReuse struct {
	// store persists the ledger and identifies files, or nil to regenerate every page.
	store PageOutputStorePort

	// records holds the ledger in memory once loaded, under mu.
	records pageOutputRecords

	// buildIdentity identifies the piko build every key is derived under.
	buildIdentity string

	// maxRecords bounds the records loaded and persisted.
	maxRecords int

	// loaded is true once the persisted ledger was read, under mu.
	loaded bool

	// persisting serialises ledger writes, so the ledger on disk is always the last one made
	// the in-memory ledger. It is held while the ledger is written.
	persisting sync.Mutex

	// mu guards records and loaded and is never held while the ledger is read or written.
	mu sync.Mutex
}

// PageOutputReuseOption configures page output reuse.
type PageOutputReuseOption func(*PageOutputReuse)

// WithMaxPageOutputRecords bounds the page outputs the ledger keeps. Outputs beyond it
// regenerate on the next build.
//
// Takes limit (int) which is the bound. It must be positive.
//
// Returns PageOutputReuseOption which sets the bound.
func WithMaxPageOutputRecords(limit int) PageOutputReuseOption {
	return func(reuse *PageOutputReuse) {
		reuse.maxRecords = limit
	}
}

// NewAlwaysRegenerate requests fresh annotation, emission and file writes for every page
// on each build.
//
// Returns *PageOutputReuse which never reuses an output.
func NewAlwaysRegenerate() *PageOutputReuse {
	return &PageOutputReuse{
		store:         nil,
		records:       nil,
		buildIdentity: "",
		maxRecords:    0,
		loaded:        true,
		persisting:    sync.Mutex{},
		mu:            sync.Mutex{},
	}
}

// NewPageOutputReuse lets production and interpreted builds keep a generated file when
// both its output key and its contents remain current.
//
// Takes store (PageOutputStorePort) which persists the ledger and identifies files.
// Takes buildIdentity (string) which identifies the running piko build. It is part of
// every key.
// Takes options (...PageOutputReuseOption) which adjust the bounds.
//
// Returns *PageOutputReuse which reuses unchanged page outputs.
// Returns error when the store or the identity is missing or a bound is invalid.
func NewPageOutputReuse(store PageOutputStorePort, buildIdentity string, options ...PageOutputReuseOption) (*PageOutputReuse, error) {
	if store == nil {
		return nil, errNoPageOutputStore
	}
	if buildIdentity == "" {
		return nil, errNoBuildIdentity
	}
	reuse := &PageOutputReuse{
		store:         store,
		records:       nil,
		buildIdentity: buildIdentity,
		maxRecords:    DefaultMaxPageOutputRecords,
		loaded:        false,
		persisting:    sync.Mutex{},
		mu:            sync.Mutex{},
	}
	for _, option := range options {
		option(reuse)
	}
	if reuse.maxRecords <= 0 {
		return nil, errInvalidPageOutputLimit
	}
	return reuse, nil
}

// Reuses reports whether the capability keeps unchanged page outputs.
//
// Returns bool which is false for NewAlwaysRegenerate.
func (r *PageOutputReuse) Reuses() bool {
	return r != nil && r.store != nil
}

// checkOrigin refuses reuse for an origin that must always regenerate.
//
// Takes policy (generator_dto.EmissionPolicy) which names the origin.
//
// Returns error which wraps errOutputReuseOutsideItsOrigins for any other origin.
func (r *PageOutputReuse) checkOrigin(policy generator_dto.EmissionPolicy) error {
	if !r.Reuses() {
		return nil
	}
	switch policy.Origin {
	case generator_dto.OriginProduction, generator_dto.OriginInterpreted:
		return nil
	default:
		return fmt.Errorf("origin %s: %w", policy.Origin, errOutputReuseOutsideItsOrigins)
	}
}

// begin starts a page output session over the latest known ledger, loading the persisted
// ledger on first use.
//
// Takes scope (pageOutputScope) which holds the generation's key inputs.
//
// Returns *pageOutputSession which decides reuse for the generation's pages.
//
// Concurrency: Loading runs outside the lock. A ledger replaced during the read takes
// precedence.
func (r *PageOutputReuse) begin(ctx context.Context, scope pageOutputScope) *pageOutputSession {
	session := &pageOutputSession{reuse: r, previous: nil, scope: scope, decided: make(map[PageOutputKey]bool), reused: atomic.Int64{}, mu: sync.Mutex{}}
	if !r.Reuses() {
		return session
	}
	scope.buildIdentity = r.buildIdentity
	session.scope = scope
	if records, loaded := r.snapshot(); loaded {
		session.previous = records
		return session
	}
	loadedRecords := r.load(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		r.records = loadedRecords
		r.loaded = true
	}
	session.previous = r.records
	return session
}

// snapshot returns the in-memory ledger once it is loaded.
//
// Returns pageOutputRecords which is the ledger. It is never modified in place.
// Returns bool which is false until the persisted ledger was read.
//
// Concurrency: The ledger is read under the lock. Published records are read-only.
func (r *PageOutputReuse) snapshot() (pageOutputRecords, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.records, r.loaded
}

// load reads and validates the persisted ledger. A missing, foreign or invalid ledger is
// ignored.
//
// Returns pageOutputRecords which holds the valid records, empty otherwise.
func (r *PageOutputReuse) load(ctx context.Context) pageOutputRecords {
	ctx, l := logger_domain.From(ctx, log)
	data, err := r.store.ReadLedger(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return pageOutputRecords{}
	}
	if err != nil {
		l.Warn(ctx, "Cannot read the page output ledger; every page is regenerated", logger_domain.Error(err))
		return pageOutputRecords{}
	}
	frame, err := decompressLedger(data)
	if err != nil {
		l.Warn(ctx, "Ignoring a page output ledger that cannot be decompressed; every page is regenerated",
			logger_domain.Error(err))
		return pageOutputRecords{}
	}
	records, err := decodePageOutputLedger(frame, r.maxRecords)
	if err != nil {
		l.Warn(ctx, "Ignoring an invalid page output ledger; every page is regenerated", logger_domain.Error(err))
		return pageOutputRecords{}
	}
	return records
}

// replace installs and persists a generation's page output records.
//
// Takes records (pageOutputRecords) which are the committed generation's records.
//
// Returns error when the ledger cannot be written. The in-memory ledger is replaced
// either way, since it describes the committed files.
//
// Concurrency: Ledger writes are serialised. Readers can use the replacement while it is
// written.
func (r *PageOutputReuse) replace(ctx context.Context, records pageOutputRecords) error {
	r.persisting.Lock()
	defer r.persisting.Unlock()
	return r.install(ctx, records)
}

// forget removes the given keys from the ledger so those pages regenerate on the next
// build.
//
// Takes keys ([]PageOutputKey) which are the keys to drop.
//
// Returns error when the ledger cannot be written.
//
// Concurrency: The write lock serialises the update with other ledger writers.
func (r *PageOutputReuse) forget(ctx context.Context, keys []PageOutputKey) error {
	r.persisting.Lock()
	defer r.persisting.Unlock()
	records, _ := r.snapshot()
	remaining := maps.Clone(records)
	for _, key := range keys {
		delete(remaining, key)
	}
	return r.install(ctx, remaining)
}

// install replaces the in-memory ledger before writing it to disk.
//
// Takes records (pageOutputRecords) which become the shared ledger and must remain
// read-only.
//
// Returns error when the write fails. The new in-memory ledger remains in effect.
//
// Concurrency: The caller must hold persisting. Readers can use the new ledger while it
// is written to disk.
func (r *PageOutputReuse) install(ctx context.Context, records pageOutputRecords) error {
	r.mu.Lock()
	r.records = records
	r.loaded = true
	r.mu.Unlock()
	frame, err := encodePageOutputLedger(records, r.maxRecords)
	if err != nil {
		return err
	}
	stored, err := compressLedger(frame)
	if err != nil {
		return err
	}
	if err := r.store.WriteLedger(ctx, stored); err != nil {
		return fmt.Errorf("writing the page output ledger: %w", err)
	}
	return nil
}

// pageOutputSession decides, for one generation, which pages keep the previous output.
type pageOutputSession struct {
	// reuse is the capability the session belongs to.
	reuse *PageOutputReuse

	// previous is the ledger as it was when the generation began and must remain read-only.
	previous pageOutputRecords

	// decided caches the reuse decision for each page output key under mu.
	decided map[PageOutputKey]bool

	// scope holds the generation's key inputs.
	scope pageOutputScope

	// reused counts the pages whose output was kept.
	reused atomic.Int64

	// mu guards decided and is not held while a file is read.
	mu sync.Mutex
}

// keyOf derives a component's page output key when the session reuses outputs.
//
// Takes entryKey (string) which is the component's per-entry annotation key.
// Takes vc (*annotator_dto.VirtualComponent) which is the component.
//
// Returns PageOutputKey which is the key.
// Returns bool which is false when the session always regenerates or the component has no
// key.
func (s *pageOutputSession) keyOf(entryKey string, vc *annotator_dto.VirtualComponent) (PageOutputKey, bool) {
	return s.keyOfWithSVGs(entryKey, vc, nil)
}

// keyOfWithSVGs derives a component's page output key including any per-component SVG
// digests when the session reuses outputs.
//
// Takes entryKey (string) which is the component's per-entry annotation key.
// Takes vc (*annotator_dto.VirtualComponent) which is the component.
// Takes svgDigests (map[string]string) which holds referenced SVG source digests, or nil.
//
// Returns PageOutputKey which is the key.
// Returns bool which is false when the session always regenerates or the component has no
// key.
func (s *pageOutputSession) keyOfWithSVGs(
	entryKey string,
	vc *annotator_dto.VirtualComponent,
	svgDigests map[string]string,
) (PageOutputKey, bool) {
	if s == nil || !s.reuse.Reuses() {
		return "", false
	}
	return s.scope.keyOfWithSVGs(entryKey, vc, svgDigests)
}

// reusable checks whether a component's output path, size, modification time and content
// hash match its ledger entry.
//
// Takes key (PageOutputKey) which is the page's output key.
// Takes vc (*annotator_dto.VirtualComponent) which is the component.
//
// Returns bool which is true when the output can be kept.
//
// Concurrency: Concurrent callers may check the same file. The first recorded decision
// applies throughout the generation.
func (s *pageOutputSession) reusable(key PageOutputKey, vc *annotator_dto.VirtualComponent) bool {
	s.mu.Lock()
	decision, known := s.decided[key]
	s.mu.Unlock()
	if known {
		return decision
	}
	file, recorded := s.previous[key]
	decision = recorded && file.path == relativeStagedPath(s.scope.baseDir, vc.VirtualGoFilePath) &&
		s.unchangedContent(file) == nil
	s.mu.Lock()
	defer s.mu.Unlock()
	if earlier, raced := s.decided[key]; raced {
		return earlier
	}
	s.decided[key] = decision
	if decision {
		s.reused.Add(1)
	}
	return decision
}

// needsTree reports whether the component needs an annotated tree for emission. A
// reusable page can omit the tree.
//
// Takes entryKey (string) which is the component's per-entry annotation key.
// Takes vc (*annotator_dto.VirtualComponent) which is the component.
//
// Returns bool which is false only for a page whose output is kept.
func (s *pageOutputSession) needsTree(entryKey string, vc *annotator_dto.VirtualComponent) bool {
	key, keyed := s.keyOf(entryKey, vc)
	if !keyed {
		return true
	}
	return !s.reusable(key, vc)
}

// unchangedContent checks that a file still has its recorded size, modification time and
// content hash.
//
// Takes file (pageOutputFile) which is the recorded file.
//
// Returns error which wraps errReusedPageOutputChanged when the file differs or cannot be
// read. A read failure also wraps the underlying error.
func (s *pageOutputSession) unchangedContent(file pageOutputFile) error {
	stat, contentHash, err := s.reuse.store.DigestOutput(file.path)
	if err != nil {
		return fmt.Errorf("%s: %w: %w", file.path, errReusedPageOutputChanged, err)
	}
	if stat.Size != file.size || stat.ModTimeNanos != file.modTimeNanos || contentHash != file.contentHash {
		return fmt.Errorf("%s: %w", file.path, errReusedPageOutputChanged)
	}
	return nil
}

// stagedPageOutput is one emitted page output waiting for its generation's commit.
type stagedPageOutput struct {
	// key is the page output key.
	key PageOutputKey

	// path is the file's staged path.
	path string

	// contentHash is the xxhash of the staged content.
	contentHash uint64
}

// stagedPageOutputs collects new and reused page records to save after commit.
type stagedPageOutputs struct {
	// session is the generation's session.
	session *pageOutputSession

	// reused maps each reused key to its recorded files.
	reused pageOutputRecords

	// emitted lists the emitted outputs with a key, in path order.
	emitted []stagedPageOutput
}

// stagePageOutputs collects a generation's page outputs from its artefacts.
//
// Takes session (*pageOutputSession) which decided reuse, or nil.
// Takes baseDir (string) which is the project root.
// Takes artefacts ([]*EmittedComponent) which are in path order.
//
// Returns *stagedPageOutputs which is nil when the session does not reuse outputs.
func stagePageOutputs(session *pageOutputSession, baseDir string, artefacts []*EmittedComponent) *stagedPageOutputs {
	if session == nil || !session.reuse.Reuses() {
		return nil
	}
	outputs := &stagedPageOutputs{session: session, reused: pageOutputRecords{}, emitted: nil}
	for _, artefact := range artefacts {
		key := PageOutputKey(artefact.OutputKey)
		if key == "" {
			continue
		}
		if artefact.ReusedOutput {
			outputs.reused[key] = session.previous[key]
			continue
		}
		outputs.emitted = append(outputs.emitted, stagedPageOutput{
			key:         key,
			path:        relativeStagedPath(baseDir, artefact.SuggestedPath),
			contentHash: xxhash.Sum64(artefact.Content),
		})
	}
	return outputs
}

// verifyReused rejects the commit if any reused file has changed or cannot be read.
//
// The check compares size, modification time and content hash. A failed check removes the
// page's key from the ledger so the next build can regenerate it.
//
// Returns error which joins the errReusedPageOutputChanged errors for all failed checks
// and any error saving the updated ledger.
func (o *stagedPageOutputs) verifyReused(ctx context.Context) error {
	if o == nil {
		return nil
	}
	var changed []PageOutputKey
	var failures []error
	for _, key := range slices.Sorted(maps.Keys(o.reused)) {
		if err := o.session.unchangedContent(o.reused[key]); err != nil {
			changed = append(changed, key)
			failures = append(failures, err)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return errors.Join(append(failures, o.session.reuse.forget(ctx, changed))...)
}

// record saves reused records and verifies newly written files against their staged
// contents before recording them. Outputs beyond the limit are regenerated on the next
// build.
//
// Returns error joining the outputs that could not be recorded and a failed ledger write.
// The committed files are unaffected.
func (o *stagedPageOutputs) record(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	if o == nil {
		return nil
	}
	records := maps.Clone(o.reused)
	var failures []error
	for _, output := range o.emitted {
		stat, contentHash, err := o.session.reuse.store.DigestOutput(output.path)
		if err != nil {
			failures = append(failures, fmt.Errorf("identifying %s: %w", output.path, err))
			continue
		}
		if contentHash != output.contentHash {
			failures = append(failures, fmt.Errorf("%s: %w", output.path, errPageOutputNotAsStaged))
			continue
		}
		records[output.key] = pageOutputFile{
			path:         output.path,
			size:         stat.Size,
			modTimeNanos: stat.ModTimeNanos,
			contentHash:  contentHash,
		}
	}
	if dropped := boundPageOutputRecords(records, o.session.reuse.maxRecords); dropped > 0 {
		l.Warn(ctx, "The page output ledger is full; the pages left out are regenerated by the next build",
			logger_domain.Int("dropped", dropped),
			logger_domain.Int("limit", o.session.reuse.maxRecords))
	}
	failures = append(failures, o.session.reuse.replace(ctx, records))
	return errors.Join(failures...)
}

// boundPageOutputRecords drops the records beyond the bound, keeping the lowest keys.
//
// Takes records (pageOutputRecords) which is trimmed in place.
// Takes limit (int) which is the bound.
//
// Returns int which is the number of records dropped.
func boundPageOutputRecords(records pageOutputRecords, limit int) int {
	if len(records) <= limit {
		return 0
	}
	dropped := slices.Sorted(maps.Keys(records))[limit:]
	for _, key := range dropped {
		delete(records, key)
	}
	return len(dropped)
}

// newLedgerCodec creates the codec the persisted ledger is compressed and read with.
//
// The ledger is read once and written once per build, so each use creates its own codec
// and closes it straight away.
//
// Returns *framecompress.Codec which the caller must close.
func newLedgerCodec() *framecompress.Codec {
	return framecompress.New(pageOutputLedgerDefault.Limits(), framecompress.WithMaxIdleCodecs(0))
}

// compressLedger compresses an encoded ledger frame for storage.
//
// Takes frame ([]byte) which is the encoded ledger.
//
// Returns []byte which is the data to store.
// Returns error when the frame cannot be compressed.
func compressLedger(frame []byte) ([]byte, error) {
	codec := newLedgerCodec()
	stored, err := codec.Encode(frame)
	if err := errors.Join(err, codec.Close()); err != nil {
		return nil, fmt.Errorf("compressing the page output ledger: %w", err)
	}
	return stored, nil
}

// decompressLedger reads the ledger frame held in stored data, compressed or plain.
//
// Takes data ([]byte) which is the stored ledger.
//
// Returns []byte which is the ledger frame.
// Returns error when the data cannot be decompressed.
func decompressLedger(data []byte) ([]byte, error) {
	codec := newLedgerCodec()
	frame, err := codec.Decode(data)
	if err := errors.Join(err, codec.Close()); err != nil {
		return nil, fmt.Errorf("decompressing the page output ledger: %w", err)
	}
	return frame, nil
}

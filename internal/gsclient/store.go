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

package gsclient

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
)

const (
	// StoreDirectory is the directory under .piko that holds published products.
	StoreDirectory = "gs"

	// catalogueFile records the current product of every compiled script.
	catalogueFile = "catalogue.json"

	// catalogueSchema versions catalogueFile.
	catalogueSchema = "piko.gs.catalogue/1"

	// compressMinimum is the smallest file published with compressed siblings.
	compressMinimum = 512

	// directoryPermission is the mode of store directories.
	directoryPermission = 0o755

	// filePermission is the mode of store files.
	filePermission = 0o644

	// DefaultRetention keeps an unreferenced generation this long, so a page loaded
	// before a rebuild can still fetch its modules.
	DefaultRetention = time.Hour
)

var (
	// ErrInvalidGeneration is returned for a generation that is not a SHA-256 in hex.
	ErrInvalidGeneration = errors.New("invalid goscript generation")

	// ErrInvalidFile is returned for a product file name that could escape the store.
	ErrInvalidFile = errors.New("invalid goscript product file name")

	generationPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Store keeps published products on disk, one immutable directory per generation, and
// the catalogue of which generation each script currently uses.
type Store struct {
	catalogue map[string]Entry
	fsys      fs.FS
	root      string
	mu        sync.Mutex
}

// ErrReadOnly is returned when a store opened from an embedded filesystem is written.
var ErrReadOnly = errors.New("goscript product store is read-only")

// OpenStoreFS opens a read-only store over fsys, the gs directory of an embedded .piko
// payload, for a self-contained binary.
func OpenStoreFS(fsys fs.FS) (*Store, error) {
	store := &Store{fsys: fsys, catalogue: map[string]Entry{}}
	data, err := fs.ReadFile(fsys, catalogueFile)
	if err == nil {
		entries, decodeErr := DecodeCatalogue(data)
		if decodeErr != nil {
			return nil, decodeErr
		}
		for _, entry := range entries {
			store.catalogue[entry.SourcePath] = entry
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading the embedded goscript catalogue: %w", err)
	}
	return store, nil
}

// readFile reads one stored file: a product file or a compressed sibling.
func (s *Store) readFile(generation, name string) ([]byte, error) {
	if s.fsys != nil {
		return fs.ReadFile(s.fsys, generation+"/"+name)
	}
	return os.ReadFile(filepath.Join(s.root, generation, filepath.FromSlash(name)))
}

// Entry is the catalogue record of one compiled script.
type Entry struct {
	// Updated is when the script was last compiled.
	Updated time.Time `json:"updated"`

	// SourcePath names the host file.
	SourcePath string `json:"source"`

	// Tag is the custom element name; empty for a page.
	Tag string `json:"tag,omitempty"`

	// Kind is "component" or "page".
	Kind string `json:"kind"`

	// Generation is the product's content address; empty when the script failed.
	Generation string `json:"generation,omitempty"`

	// Target is the browser target.
	Target string `json:"target,omitempty"`

	// Package is the goscript package path.
	Package string `json:"package,omitempty"`

	// EntryURL is the module the page imports.
	EntryURL string `json:"entry,omitempty"`

	// Integrity is the SRI hash of the entry module.
	Integrity string `json:"integrity,omitempty"`

	// NativeModule is the store path of the wasm-native module of a native build.
	NativeModule string `json:"native_module,omitempty"`

	// Diagnostics lists the problems of the last compile.
	Diagnostics []string `json:"diagnostics,omitempty"`

	// Explain holds goscript's explain remarks for the product, when requested.
	Explain []string `json:"explain,omitempty"`

	// UsesWasm reports whether the page loads WebAssembly for this script.
	UsesWasm bool `json:"uses_wasm,omitempty"`
}

// catalogueDocument is the on-disk form of the catalogue.
type catalogueDocument struct {
	Schema  string           `json:"schema"`
	Entries map[string]Entry `json:"entries"`
}

// CatalogueFileName is the name of the catalogue file in a store directory.
const CatalogueFileName = catalogueFile

// DecodeCatalogue reads a catalogue file's entries, sorted by source path.
func DecodeCatalogue(data []byte) ([]Entry, error) {
	var document catalogueDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decoding the goscript catalogue: %w", err)
	}
	if document.Schema != catalogueSchema {
		return nil, fmt.Errorf("decoding the goscript catalogue: schema %q, want %q", document.Schema, catalogueSchema)
	}
	entries := make([]Entry, 0, len(document.Entries))
	for _, entry := range document.Entries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].SourcePath < entries[j].SourcePath })
	return entries, nil
}

// OpenStore opens or creates the store at root and reads its catalogue.
func OpenStore(root string) (*Store, error) {
	if err := os.MkdirAll(root, directoryPermission); err != nil {
		return nil, fmt.Errorf("creating the goscript product store: %w", err)
	}
	store := &Store{root: root, catalogue: map[string]Entry{}}
	data, err := os.ReadFile(filepath.Join(root, catalogueFile))
	if err == nil {
		var document catalogueDocument
		if json.Unmarshal(data, &document) == nil && document.Schema == catalogueSchema && document.Entries != nil {
			store.catalogue = document.Entries
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading the goscript catalogue: %w", err)
	}
	return store, nil
}

// Root returns the store directory.
func (s *Store) Root() string {
	return s.root
}

// Has reports whether generation is published.
func (s *Store) Has(generation string) bool {
	if !generationPattern.MatchString(generation) {
		return false
	}
	if s.fsys != nil {
		info, err := fs.Stat(s.fsys, generation)
		return err == nil && info.IsDir()
	}
	info, err := os.Stat(filepath.Join(s.root, generation))
	return err == nil && info.IsDir()
}

// Publish writes files as generation. A generation is immutable: publishing one that
// exists does nothing. Files are written to a private directory and renamed into place,
// so a reader never sees a partial generation. Script and WebAssembly files of 512 bytes
// or more get gzip and brotli siblings for the handler.
func (s *Store) Publish(generation string, files map[string][]byte) error {
	if !generationPattern.MatchString(generation) {
		return fmt.Errorf("%w: %q", ErrInvalidGeneration, generation)
	}
	if s.fsys != nil {
		return ErrReadOnly
	}
	if s.Has(generation) {
		return nil
	}
	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix)
	staging := filepath.Join(s.root, ".staging-"+generation[:16]+"-"+hex.EncodeToString(suffix))
	if err := os.MkdirAll(staging, directoryPermission); err != nil {
		return fmt.Errorf("staging goscript generation: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()
	for name, data := range files {
		if err := ValidFileName(name); err != nil {
			return err
		}
		target := filepath.Join(staging, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), directoryPermission); err != nil {
			return fmt.Errorf("staging goscript file %s: %w", name, err)
		}
		if err := os.WriteFile(target, data, filePermission); err != nil {
			return fmt.Errorf("staging goscript file %s: %w", name, err)
		}
		if compressible(name) && len(data) >= compressMinimum {
			if err := writeCompressed(target, data); err != nil {
				return err
			}
		}
	}
	if err := os.Rename(staging, filepath.Join(s.root, generation)); err != nil && !s.Has(generation) {
		return fmt.Errorf("publishing goscript generation %s: %w", generation, err)
	}
	return nil
}

// ReadFile returns one file of a generation.
func (s *Store) ReadFile(generation, name string) ([]byte, error) {
	if !generationPattern.MatchString(generation) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidGeneration, generation)
	}
	if err := ValidFileName(name); err != nil {
		return nil, err
	}
	data, err := s.readFile(generation, name)
	if err != nil {
		return nil, fmt.Errorf("reading goscript file %s/%s: %w", generation, name, err)
	}
	return data, nil
}

// Path returns the file path of one file of a generation, after validating the names.
func (s *Store) Path(generation, name string) (string, error) {
	if !generationPattern.MatchString(generation) {
		return "", fmt.Errorf("%w: %q", ErrInvalidGeneration, generation)
	}
	if err := ValidFileName(name); err != nil {
		return "", err
	}
	return filepath.Join(s.root, generation, filepath.FromSlash(name)), nil
}

// Record stores entry as the current product of its source and saves the catalogue.
func (s *Store) Record(entry Entry) error {
	if s.fsys != nil {
		return ErrReadOnly
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if previous, ok := s.catalogue[entry.SourcePath]; ok && sameEntry(previous, entry) {
		return nil
	}
	s.catalogue[entry.SourcePath] = entry
	return s.saveLocked()
}

// Entries returns the catalogue sorted by source path.
func (s *Store) Entries() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := make([]Entry, 0, len(s.catalogue))
	for _, entry := range s.catalogue {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].SourcePath < entries[j].SourcePath })
	return entries
}

// UsesWasm reports whether any current product loads WebAssembly in the browser.
func (s *Store) UsesWasm() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.catalogue {
		if entry.UsesWasm {
			return true
		}
	}
	return false
}

// Prune removes generations no catalogue entry references that are older than
// retention, and stale staging directories. A referenced generation is never removed,
// whatever its age, so a page served from the catalogue always finds its modules.
//
// Returns int which is the number of generations removed.
func (s *Store) Prune(now time.Time, retention time.Duration) (int, error) {
	if s.fsys != nil {
		return 0, nil
	}
	s.mu.Lock()
	referenced := make(map[string]bool, len(s.catalogue))
	for _, entry := range s.catalogue {
		if entry.Generation != "" {
			referenced[entry.Generation] = true
		}
	}
	s.mu.Unlock()
	children, err := os.ReadDir(s.root)
	if err != nil {
		return 0, fmt.Errorf("listing the goscript product store: %w", err)
	}
	removed := 0
	var errs []error
	for _, child := range children {
		name := child.Name()
		if !child.IsDir() || referenced[name] {
			continue
		}
		staging := strings.HasPrefix(name, ".staging-")
		if !staging && !generationPattern.MatchString(name) {
			continue
		}
		info, err := child.Info()
		if err != nil || now.Sub(info.ModTime()) < retention {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.root, name)); err != nil {
			errs = append(errs, err)
			continue
		}
		if !staging {
			removed++
		}
	}
	return removed, errors.Join(errs...)
}

// stat resolves a product member inside its generation store.
func (s *Store) stat(name string) (info fs.FileInfo, err error) {
	if s.fsys != nil {
		return fs.Stat(s.fsys, name)
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return root.Stat(filepath.FromSlash(name))
}

// saveLocked writes the catalogue atomically. The caller holds s.mu.
func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(catalogueDocument{Schema: catalogueSchema, Entries: s.catalogue}, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the goscript catalogue: %w", err)
	}
	temporary := filepath.Join(s.root, catalogueFile+".tmp")
	if err := os.WriteFile(temporary, data, filePermission); err != nil {
		return fmt.Errorf("writing the goscript catalogue: %w", err)
	}
	if err := os.Rename(temporary, filepath.Join(s.root, catalogueFile)); err != nil {
		return fmt.Errorf("writing the goscript catalogue: %w", err)
	}
	return nil
}

// sameEntry compares two entries ignoring the update time.
func sameEntry(a, b Entry) bool {
	a.Updated, b.Updated = time.Time{}, time.Time{}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right)
}

// ValidFileName rejects a product file name that is absolute, has dot segments or
// backslashes, or names a compressed sibling.
func ValidFileName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) ||
		path.Clean(name) != name || !fs.ValidPath(name) {
		return fmt.Errorf("%w: %q", ErrInvalidFile, name)
	}
	return nil
}

// compressible reports whether a product file gets compressed siblings.
func compressible(name string) bool {
	switch path.Ext(name) {
	case ".mjs", ".js", ".wasm", ".map", ".json":
		return true
	}
	return false
}

// writeCompressed writes the .gz and .br siblings of target.
func writeCompressed(target string, data []byte) error {
	var gz bytes.Buffer
	gzipWriter, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	_, _ = gzipWriter.Write(data)
	if err := gzipWriter.Close(); err != nil {
		return fmt.Errorf("compressing %s: %w", target, err)
	}
	var br bytes.Buffer
	brotliWriter := brotli.NewWriterLevel(&br, brotli.BestCompression)
	_, _ = brotliWriter.Write(data)
	if err := brotliWriter.Close(); err != nil {
		return fmt.Errorf("compressing %s: %w", target, err)
	}
	if err := os.WriteFile(target+".gz", gz.Bytes(), filePermission); err != nil {
		return fmt.Errorf("writing %s.gz: %w", target, err)
	}
	if err := os.WriteFile(target+".br", br.Bytes(), filePermission); err != nil {
		return fmt.Errorf("writing %s.br: %w", target, err)
	}
	return nil
}

// Integrity returns the sha384 subresource integrity value of data.
func Integrity(data []byte) string {
	sum := sha512.Sum384(data)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

// PrivateDebugFile recognises native debug inputs in older generations,
// including compressed copies. Browser maps have no native symbol table.
func PrivateDebugFile(name string, stat func(string) (fs.FileInfo, error)) (bool, error) {
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".br")
	if strings.HasSuffix(name, ".wasm.symbols.json") {
		return true, nil
	}
	if !strings.HasSuffix(name, ".wasm.map") {
		return false, nil
	}
	_, err := stat(strings.TrimSuffix(name, ".map") + ".symbols.json")
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking the native symbols of %s: %w", name, err)
	}
	return true, nil
}

// Digest returns the hex SHA-256 of data.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

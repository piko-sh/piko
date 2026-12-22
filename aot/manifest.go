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

package aot

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
)

const (
	SchemaV1        = "piko.aot/1"
	SchemaV2        = "piko.aot/2"
	Schema          = "piko.aot/3"
	Dir             = "aot"
	ManifestName    = "manifest.json"
	TypesDirectory  = "types"
	TypesSuffix     = ".aot-types"
	TypesSchema     = "piko.aot-types/1"
	EnvRequest      = "PIKO_NATIVE_AOT"
	OriginFramework = "framework"
	OriginApp       = "app"

	// KindScript marks a JavaScript entry. Entries of /1 and /2 manifests are all
	// scripts.
	KindScript = "script"

	// KindWasm marks a WebAssembly module entry, which a native build translates to C
	// (wasm2c) and links into the application instead of interpreting.
	KindWasm = "wasm"

	// MediaTypeScript is the media type of a script entry.
	MediaTypeScript = "text/javascript"

	// MediaTypeWasm is the media type of a WebAssembly entry.
	MediaTypeWasm = "application/wasm"

	// WasmABISuffix ends the name of a WebAssembly module's C ABI header sidecar.
	WasmABISuffix = ".h"

	// WasmImportsSuffix ends the name of a WebAssembly module's imports list sidecar.
	WasmImportsSuffix = ".imports.json"

	// WasmSymbolsSuffix ends the name of a WebAssembly module's symbol table sidecar,
	// which maps each wasm2c function symbol to its source function, file and line.
	WasmSymbolsSuffix = ".symbols.json"
)

// Build identifies the generator's release and the Piko version it used.
type Build struct {
	Release     string `json:"release"`
	PikoVersion string `json:"piko_version"`
}

// Manifest lists the JavaScript and WebAssembly inputs and optional debugging and
// compilation artifacts.
type Manifest struct {
	Schema  string  `json:"schema"`
	Build   Build   `json:"build,omitzero"`
	Entries []Entry `json:"entries"`
}

// Entry identifies one script or WebAssembly module and the artifacts generated from
// its exact bytes. URLs are origin-relative. An empty URL means the build specifies no
// such route.
//
// Kind and MediaType are set by /3 generators; use EntryKind to read the kind of an
// entry from any schema. A wasm entry may name an ABI header (the C declarations of its
// imports and exports), an imports list (the JSON import descriptors the host glue is
// generated from) and a symbol table (wasm2c symbols to source lines) as sidecars.
type Entry struct {
	Path            string `json:"path"`
	Kind            string `json:"kind,omitzero"`
	MediaType       string `json:"media_type,omitzero"`
	SHA256          string `json:"sha256"`
	Size            int    `json:"size"`
	Origin          string `json:"origin"`
	SourceMap       string `json:"source_map,omitzero"`
	SourceMapSHA256 string `json:"source_map_sha256,omitzero"`
	SourceMapReason string `json:"source_map_reason,omitzero"`
	ServedURL       string `json:"served_url,omitzero"`
	ImmutableURL    string `json:"immutable_url,omitzero"`
	Variant         string `json:"variant,omitzero"`
	Integrity       string `json:"integrity,omitzero"`
	Types           string `json:"types,omitzero"`
	TypesSHA256     string `json:"types_sha256,omitzero"`
	ABI             string `json:"abi,omitzero"`
	ABISHA256       string `json:"abi_sha256,omitzero"`
	Imports         string `json:"imports,omitzero"`
	ImportsSHA256   string `json:"imports_sha256,omitzero"`
	Symbols         string `json:"symbols,omitzero"`
	SymbolsSHA256   string `json:"symbols_sha256,omitzero"`
}

// EntryKind returns the entry's kind, KindScript for entries that do not name one
// (every entry of a /1 or /2 manifest).
func (e Entry) EntryKind() string {
	if e.Kind == "" {
		return KindScript
	}
	return e.Kind
}

// IsWasm reports whether the entry is a WebAssembly module.
func (e Entry) IsWasm() bool {
	return e.EntryKind() == KindWasm
}

// Limits bounds the input and the number of entries Decode may retain.
// Zero selects the default of 8 MiB or 10,000 entries, respectively.
type Limits struct {
	MaxBytes   int64
	MaxEntries int
}

// Decode reads one v1, v2 or v3 manifest. It rejects unknown schema versions,
// invalid artifact references, duplicate script paths and trailing JSON.
// Additional fields within a recognized version are permitted.
func Decode(r io.Reader, limits Limits) (Manifest, error) {
	if limits.MaxBytes == 0 {
		limits.MaxBytes = 8 << 20
	}
	if limits.MaxEntries == 0 {
		limits.MaxEntries = 10000
	}
	if limits.MaxBytes < 0 || limits.MaxBytes == math.MaxInt64 || limits.MaxEntries < 0 {
		return Manifest{}, fmt.Errorf("invalid AOT manifest limits")
	}
	input := &io.LimitedReader{R: r, N: limits.MaxBytes + 1}
	decoder := json.NewDecoder(input)
	m, err := decodeManifest(decoder, limits.MaxEntries)
	if err == nil {
		if _, end := decoder.Token(); end != io.EOF {
			err = fmt.Errorf("trailing data after AOT manifest")
		}
	}
	if input.N == 0 {
		return Manifest{}, fmt.Errorf("AOT manifest exceeds %d bytes", limits.MaxBytes)
	}
	if err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func decodeManifest(d *json.Decoder, maxEntries int) (Manifest, error) {
	start, err := d.Token()
	if err != nil {
		return Manifest{}, err
	}
	if start != json.Delim('{') {
		return Manifest{}, fmt.Errorf("expected an AOT manifest object")
	}
	var m Manifest
	keys := make(map[string]bool)
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return Manifest{}, err
		}
		name, ok := key.(string)
		if !ok || keys[name] {
			return Manifest{}, fmt.Errorf("invalid or repeated manifest field %q", key)
		}
		keys[name] = true
		switch name {
		case "schema":
			err = d.Decode(&m.Schema)
		case "build":
			err = d.Decode(&m.Build)
		case "entries":
			m.Entries, err = decodeEntries(d, maxEntries)
		default:
			var discard json.RawMessage
			err = d.Decode(&discard)
		}
		if err != nil {
			return Manifest{}, fmt.Errorf("AOT manifest %s: %w", name, err)
		}
	}
	if _, err := d.Token(); err != nil {
		return Manifest{}, err
	}
	switch m.Schema {
	case SchemaV1:
	case SchemaV2, Schema:
		if m.Build.Release == "" || m.Build.PikoVersion == "" {
			return Manifest{}, fmt.Errorf("missing AOT build identity")
		}
	default:
		return Manifest{}, fmt.Errorf("unsupported AOT manifest schema %q", m.Schema)
	}
	if !keys["entries"] {
		return Manifest{}, fmt.Errorf("missing AOT manifest entries")
	}
	for _, entry := range m.Entries {
		if err := validKind(m.Schema, entry); err != nil {
			return Manifest{}, err
		}
	}
	return m, nil
}

// validKind checks an entry's kind, media type and wasm sidecars against the schema
// it was decoded under. Before /3 only scripts exist, and fields /3 added are ignored
// like any other unknown field, so they must not change what a /2 reader sees.
func validKind(schema string, entry Entry) error {
	if schema != Schema {
		if entry.Kind != "" && entry.Kind != KindScript {
			return fmt.Errorf("entry %q has kind %q, which needs schema %s", entry.Path, entry.Kind, Schema)
		}
		return nil
	}
	switch entry.Kind {
	case KindScript:
		if entry.MediaType != MediaTypeScript || entry.ABI != "" || entry.Imports != "" || entry.Symbols != "" {
			return fmt.Errorf("invalid script entry %q", entry.Path)
		}
	case KindWasm:
		if entry.MediaType != MediaTypeWasm || entry.SourceMap != "" || entry.Types != "" {
			return fmt.Errorf("invalid wasm entry %q", entry.Path)
		}
	default:
		return fmt.Errorf("entry %q has unknown kind %q", entry.Path, entry.Kind)
	}
	return nil
}

func decodeEntries(d *json.Decoder, limit int) ([]Entry, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	if token == nil {
		return nil, nil
	} // Older generators encode empty slices as null.
	if token != json.Delim('[') {
		return nil, fmt.Errorf("expected an array")
	}
	var entries []Entry
	seen := make(map[string]bool)
	for d.More() {
		if len(entries) == limit {
			return nil, fmt.Errorf("more than %d entries", limit)
		}
		var entry Entry
		if err := d.Decode(&entry); err != nil {
			return nil, err
		}
		if !validFile(entry.Path) || !validHash(entry.SHA256) || entry.Size < 0 || seen[entry.Path] {
			return nil, fmt.Errorf("invalid or duplicate entry %q", entry.Path)
		}
		if !validSidecar(entry.SourceMap, entry.SourceMapSHA256) || !validSidecar(entry.Types, entry.TypesSHA256) ||
			!validSidecar(entry.ABI, entry.ABISHA256) || !validSidecar(entry.Imports, entry.ImportsSHA256) ||
			!validSidecar(entry.Symbols, entry.SymbolsSHA256) {
			return nil, fmt.Errorf("invalid sidecar reference for %q", entry.Path)
		}
		seen[entry.Path] = true
		entries = append(entries, entry)
	}
	_, err = d.Token()
	return entries, err
}

func validFile(path string) bool {
	return path != "." && fs.ValidPath(path) && !strings.ContainsAny(path, "\\\x00")
}

func validHash(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	var digest [32]byte
	_, err := hex.Decode(digest[:], []byte(s))
	return err == nil
}

func validSidecar(path, hash string) bool {
	if path == "" {
		return hash == ""
	}
	return validFile(path) && validHash(hash)
}

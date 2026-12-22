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

package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"piko.sh/piko/aot"
)

const (
	// maximumAOTManifestBytes is the largest native AOT manifest the build reads to
	// check it.
	maximumAOTManifestBytes = 64 << 20

	// nativeAOTMode is the only generate mode that writes the native AOT manifest.
	nativeAOTMode = "all"

	// nativeAOTHint says how to make the generator write the native AOT manifest.
	nativeAOTHint = "add aotgen.Option() to the options of the generator in cmd/generator"

	// distDirectory is the project directory the generator writes its outputs to.
	distDirectory = "dist"
)

var (
	// errNativeAOTMode is returned when --native-aot is used with a generate mode that
	// does not write the manifest.
	errNativeAOTMode = errors.New("--native-aot needs --mode all")

	// errAOTManifestMissing is returned when the generator wrote no native AOT manifest.
	errAOTManifestMissing = errors.New("the generator wrote no dist/aot/manifest.json; " + nativeAOTHint)

	// errAOTManifestStale is returned when the native AOT manifest is older than the
	// build.
	errAOTManifestStale = errors.New("dist/aot/manifest.json is older than this build, so the generator did not write it; " + nativeAOTHint)

	// errAOTManifestInvalid is returned when the native AOT manifest cannot be read as one.
	errAOTManifestInvalid = errors.New("dist/aot/manifest.json is not a native AOT manifest")

	// errAOTWasmInvalid is returned when a WebAssembly entry of the manifest does not
	// match the module or sidecars under dist.
	errAOTWasmInvalid = errors.New("a WebAssembly entry of dist/aot/manifest.json is unusable")

	// wasmHeader is the magic number and binary version 1 every WebAssembly module
	// starts with.
	wasmHeader = []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
)

// maximumWasmBytes is the largest WebAssembly module or sidecar the build reads to
// check it.
const maximumWasmBytes = 256 << 20

// verifyAOTManifest checks that the project's generator wrote a fresh native AOT
// manifest during this build. The manifest must come from the generator, so that its
// framework scripts are the ones the application serves.
//
// Takes dist (string) which is the project's dist directory.
// Takes buildStart (time.Time) which is when the generator was started.
//
// Returns error which wraps errAOTManifestMissing, errAOTManifestStale or
// errAOTManifestInvalid when the manifest is not usable.
func verifyAOTManifest(dist string, buildStart time.Time) error {
	root, err := os.OpenRoot(dist)
	if errors.Is(err, fs.ErrNotExist) {
		return errAOTManifestMissing
	}
	if err != nil {
		return fmt.Errorf("opening the dist directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(path.Join(aot.Dir, aot.ManifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return errAOTManifestMissing
	}
	if err != nil {
		return fmt.Errorf("opening the native AOT manifest: %w", err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("checking the native AOT manifest: %w", err)
	}
	if info.ModTime().Before(buildStart.Truncate(time.Second)) {
		return errAOTManifestStale
	}
	manifest, err := aot.Decode(file, aot.Limits{MaxBytes: maximumAOTManifestBytes})
	if err != nil {
		return fmt.Errorf("%w: %w", errAOTManifestInvalid, err)
	}
	for _, entry := range manifest.Entries {
		if !entry.IsWasm() {
			continue
		}
		if err := verifyWasmEntry(root, entry); err != nil {
			return fmt.Errorf("%w: %s: %w", errAOTWasmInvalid, entry.Path, err)
		}
	}
	return nil
}

// verifyWasmEntry checks that a WebAssembly entry names a real module of the recorded
// size and hash, and that its ABI header, imports list and symbol table match their
// hashes, so the
// native build never translates bytes other than the ones the generator listed.
//
// Takes root (*os.Root) which is the dist directory.
// Takes entry (aot.Entry) which is the WebAssembly entry.
//
// Returns error when the module or a sidecar is missing, altered or malformed.
func verifyWasmEntry(root *os.Root, entry aot.Entry) error {
	module, err := readDistFile(root, entry.Path)
	if err != nil {
		return err
	}
	if len(module) != entry.Size || digestHex(module) != entry.SHA256 {
		return errors.New("module does not match its recorded size and hash")
	}
	if !bytes.HasPrefix(module, wasmHeader) {
		return errors.New("module is not a version 1 WebAssembly binary")
	}
	if entry.ABI != "" {
		abi, err := readDistFile(root, entry.ABI)
		if err != nil {
			return err
		}
		if digestHex(abi) != entry.ABISHA256 {
			return fmt.Errorf("ABI header %s does not match its hash", entry.ABI)
		}
	}
	if entry.Imports != "" {
		imports, err := readDistFile(root, entry.Imports)
		if err != nil {
			return err
		}
		if digestHex(imports) != entry.ImportsSHA256 {
			return fmt.Errorf("imports list %s does not match its hash", entry.Imports)
		}
		if err := checkImportsDocument(imports); err != nil {
			return fmt.Errorf("imports list %s: %w", entry.Imports, err)
		}
	}
	if entry.Symbols != "" {
		symbols, err := readDistFile(root, entry.Symbols)
		if err != nil {
			return err
		}
		if digestHex(symbols) != entry.SymbolsSHA256 {
			return fmt.Errorf("symbol table %s does not match its hash", entry.Symbols)
		}
	}
	return nil
}

// checkImportsDocument accepts an imports list as a JSON array of import descriptors, or
// as goscript's goscript-wasm-imports/1 document, an object whose version names it.
//
// Takes imports ([]byte) which is the sidecar's content.
//
// Returns error when it is neither.
func checkImportsDocument(imports []byte) error {
	var list []json.RawMessage
	if err := json.Unmarshal(imports, &list); err == nil {
		return nil
	}
	var document struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(imports, &document); err != nil {
		return fmt.Errorf("is not a JSON array or object: %w", err)
	}
	if !strings.HasPrefix(document.Version, "goscript-wasm-imports/") {
		return fmt.Errorf("has unknown version %q", document.Version)
	}
	return nil
}

// readDistFile reads one file under dist within maximumWasmBytes.
//
// Takes root (*os.Root) which is the dist directory.
// Takes name (string) which is the file's slash-separated path relative to dist.
//
// Returns []byte which is the file's content.
// Returns error when the file cannot be read or is too large.
func readDistFile(root *os.Root, name string) ([]byte, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", name, err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maximumWasmBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	if len(data) > maximumWasmBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, maximumWasmBytes)
	}
	return data, nil
}

// digestHex returns the lower-case hex SHA-256 of data.
//
// Takes data ([]byte) which is the data to hash.
//
// Returns string which is the digest.
func digestHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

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
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// pkScriptCompilerVersion identifies the compiler version used in script cache keys.
	pkScriptCompilerVersion = "pk-script-compiler/2"

	// pkScriptArtefactPrefix is the artefact namespace of compiled PK scripts. The registry
	// matches it to choose the PK script profiles.
	pkScriptArtefactPrefix = "pk-js/"

	// pkScriptArtefactSuffix is the extension of a compiled PK script artefact.
	pkScriptArtefactSuffix = ".js"

	// pkSourceSuffix is the extension of a PK source file, stripped from the page path.
	pkSourceSuffix = ".pk"

	// pkScriptHashSeparator separates the fields of a content hash so no two inputs
	// concatenate to the same bytes.
	pkScriptHashSeparator = "\x00"

	// DefaultCompileMemoBytes bounds the compiled scripts a compiler remembers by default.
	DefaultCompileMemoBytes = 64 << 20
)

var (
	// errInvalidPKScriptPath reports an empty, absolute or noncanonical page path, or a path
	// that escapes the project.
	errInvalidPKScriptPath = errors.New("invalid PK script page path")
)

// CompiledScript is a PK client script compiled for the browser, ready for a sink to
// store.
type CompiledScript struct {
	// ID is the artefact ID of the script, "pk-js/<page path without .pk>.js". It is empty
	// when the source was blank and nothing should be stored.
	ID string

	// Code is the compiled ES module JavaScript.
	Code []byte
}

// PKScriptSource is one PK client script to compile and everything that decides its
// compiled output.
type PKScriptSource struct {
	// Source is the TypeScript or JavaScript of the script block.
	Source string

	// PagePath is the project-relative, slash-separated path of the owning file, with or
	// without the .pk suffix (for example "pages/checkout").
	PagePath string

	// ModuleName is the Go module name the transpiler uses to rewrite "@/" imports.
	ModuleName string

	// Target says whether the script belongs to a page, a partial or a plain module, and
	// names the partial.
	Target generator_dto.ClientScriptTarget
}

// IsBlank reports whether the source holds nothing but white space, so compiling it
// yields no artefact.
//
// Returns bool which is true when the source is blank.
func (s PKScriptSource) IsBlank() bool {
	return strings.TrimSpace(s.Source) == ""
}

// ContentHash hashes the compiler version, source, page path, module name and script
// target for cache lookups.
//
// Returns string which is the hex-encoded 64-bit hash.
func (s PKScriptSource) ContentHash() string {
	digest := xxhash.New()
	for _, field := range []string{
		pkScriptCompilerVersion,
		s.Source,
		s.PagePath,
		s.ModuleName,
		strconv.Itoa(int(s.Target.Kind)),
		s.Target.PartialName,
		s.Target.ScopeToken,
	} {
		_, _ = digest.WriteString(field)
		_, _ = digest.WriteString(pkScriptHashSeparator)
	}
	var sum [8]byte
	binary.BigEndian.PutUint64(sum[:], digest.Sum64())
	return hex.EncodeToString(sum[:])
}

// PKScriptCompiler compiles PK client scripts for their targets and assigns artefact IDs.
//
// A byte-limited cache keyed by PKScriptSource.ContentHash lets builds reuse unchanged
// scripts.
type PKScriptCompiler struct {
	// memo maps a script's content hash to its compiled form.
	memo *boundedmemo.Memo[string, CompiledScript]

	// transpile converts the transformed TypeScript to JavaScript.
	transpile func(ctx context.Context, source string, options TranspileOptions) (*TranspileResult, error)
}

// PKScriptCompilerOption configures a PKScriptCompiler.
type PKScriptCompilerOption func(*pkScriptCompilerOptions)

// pkScriptCompilerOptions holds a compiler's bounds.
type pkScriptCompilerOptions struct {
	// memoBytes bounds the compiled scripts the compiler remembers.
	memoBytes int64
}

// NewPKScriptCompiler creates a PK script compiler.
//
// Takes options (...PKScriptCompilerOption) which adjust its compile memo.
//
// Returns *PKScriptCompiler which is safe for concurrent use.
func NewPKScriptCompiler(options ...PKScriptCompilerOption) *PKScriptCompiler {
	settings := pkScriptCompilerOptions{memoBytes: DefaultCompileMemoBytes}
	for _, option := range options {
		option(&settings)
	}
	if settings.memoBytes <= 0 {
		settings.memoBytes = DefaultCompileMemoBytes
	}
	return &PKScriptCompiler{
		memo:      boundedmemo.New(boundedmemo.WithMaxBytes(settings.memoBytes, compiledScriptBytes)),
		transpile: NewJSTranspiler().Transpile,
	}
}

// Compile transforms, transpiles and names one PK client script, or returns the
// remembered result of an earlier compile of the same inputs.
//
// Takes script (PKScriptSource) which is the script and what decides its output.
//
// Returns CompiledScript which is the compiled script, or the zero value with an empty ID
// when the source is blank.
// Returns error which wraps errInvalidPKScriptPath when the page path cannot name an
// artefact, or when the target is not valid or the source does not parse.
func (c *PKScriptCompiler) Compile(ctx context.Context, script PKScriptSource) (CompiledScript, error) {
	ctx, l := logger_domain.From(ctx, log)
	if script.IsBlank() {
		return CompiledScript{}, nil
	}
	key := script.ContentHash()
	if compiled, ok := c.memo.Get(key); ok {
		return compiled, nil
	}
	compiled, err := c.compile(ctx, script)
	if err != nil {
		return CompiledScript{}, err
	}
	if err := c.memo.Put(key, compiled); err != nil {
		l.Warn(ctx, "A compiled client script is larger than the compile memo and is not remembered",
			logger_domain.String("artefact_id", compiled.ID), logger_domain.Error(err))
	}
	return compiled, nil
}

// compile transforms, transpiles and names one script.
//
// Takes script (PKScriptSource) which is the script.
//
// Returns CompiledScript which is the compiled script.
// Returns error when the page path, target or source is invalid.
func (c *PKScriptCompiler) compile(ctx context.Context, script PKScriptSource) (CompiledScript, error) {
	artefactID, err := pkScriptArtefactID(script.PagePath)
	if err != nil {
		return CompiledScript{}, err
	}
	transformedSource, err := transformPKSource(ctx, script.Source, script.Target)
	if err != nil {
		return CompiledScript{}, fmt.Errorf("preparing PK JS for %s: %w", script.PagePath, err)
	}
	result, err := c.transpile(ctx, transformedSource, TranspileOptions{
		Filename:   pkScriptFilename(artefactID),
		ModuleName: script.ModuleName,
		Minify:     false,
	})
	if err != nil {
		return CompiledScript{}, fmt.Errorf("transpiling PK JS for %s: %w", script.PagePath, err)
	}
	return CompiledScript{ID: artefactID, Code: []byte(result.Code)}, nil
}

// WithCompileMemoBytes bounds the bytes of compiled scripts the compiler remembers. A
// script larger than the bound is compiled every time.
//
// Takes limit (int64) which is the bound in bytes. A non-positive limit keeps the
// default.
//
// Returns PKScriptCompilerOption which sets the bound.
func WithCompileMemoBytes(limit int64) PKScriptCompilerOption {
	return func(options *pkScriptCompilerOptions) {
		options.memoBytes = limit
	}
}

// pkScriptArtefactID maps a page path to its compiled script name under pk-js, replacing
// the optional .pk suffix with .js.
//
// Takes pagePath (string) which is the project-relative, slash-separated path of the
// owning file, with or without the .pk suffix.
//
// Returns string which is the artefact ID.
// Returns error which wraps errInvalidPKScriptPath when the path is empty, absolute, not
// in canonical form (no "." or ".." elements, no empty elements) or names the project
// root.
func pkScriptArtefactID(pagePath string) (string, error) {
	withoutSuffix := strings.TrimSuffix(pagePath, pkSourceSuffix)
	if withoutSuffix == "" || withoutSuffix == "." || !fs.ValidPath(withoutSuffix) {
		return "", fmt.Errorf("%w: %q", errInvalidPKScriptPath, pagePath)
	}
	return pkScriptArtefactPrefix + withoutSuffix + pkScriptArtefactSuffix, nil
}

// pkScriptFilename gives the transpiler the artefact's base name with a .ts extension.
//
// Takes artefactID (string) which is a valid PK script artefact ID.
//
// Returns string which is the file name, for example "checkout.ts".
func pkScriptFilename(artefactID string) string {
	return strings.TrimSuffix(path.Base(artefactID), pkScriptArtefactSuffix) + ".ts"
}

// compiledScriptBytes is the memory a remembered compiled script holds.
//
// Takes key (string) which is its content hash.
// Takes script (CompiledScript) which is the compiled script.
//
// Returns int64 which is the size in bytes.
func compiledScriptBytes(key string, script CompiledScript) int64 {
	return int64(len(key) + len(script.ID) + len(script.Code))
}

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

package clientscript

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"piko.sh/piko/internal/sfcparser"
)

// Kind is the kind of file a client script belongs to.
type Kind int

const (
	// KindComponent is a .pkc web component.
	KindComponent Kind = iota

	// KindPage is a .pk page or partial.
	KindPage
)

// String returns the kind's name.
func (k Kind) String() string {
	if k == KindPage {
		return "page"
	}
	return "component"
}

// Severity values of a Diagnostic, the same words compiler_dto uses.
const (
	// SeverityError stops the build.
	SeverityError = "error"

	// SeverityWarning is reported and the build goes on.
	SeverityWarning = "warning"
)

// Target names the output a compiler produces for one script.
type Target string

const (
	// TargetJS is an ES module, the default and the only target in development.
	TargetJS Target = "js"

	// TargetWasmBrowser is a WebAssembly module with its JavaScript loader.
	TargetWasmBrowser Target = "wasm-browser"

	// TargetWasmNative is a WebAssembly module for a native host, which wasm2c translates
	// to C. It is produced beside the browser target by a native AOT build.
	TargetWasmNative Target = "wasm-native"
)

// Request is one client script to compile.
type Request struct {
	// Attributes holds the script element's attributes.
	Attributes map[string]string

	// SourcePath names the host file, as the build knows it.
	SourcePath string

	// HostText is the whole host file. Diagnostics are reported against it.
	HostText string

	// Content is the script's text.
	Content string

	// TagName is the component's custom element name; empty for a page.
	TagName string

	// ContentLocation is where Content starts in HostText (1-based line and byte
	// column).
	ContentLocation sfcparser.Location

	// Kind is the kind of the host file.
	Kind Kind
}

// Lang returns the request's normalised client language.
func (r *Request) Lang() string {
	script := sfcparser.Script{Attributes: r.Attributes}
	return script.ClientLang()
}

// Diagnostic is a problem in a client script, positioned in the host file.
type Diagnostic struct {
	// Severity is SeverityError or SeverityWarning.
	Severity string

	// Code is the compiler's code, such as "flow.unhandled-error".
	Code string

	// Message explains the problem.
	Message string

	// Phase is the compiler phase that found it, when known.
	Phase string

	// Line is the 1-based line in the host file.
	Line int

	// Column is the 1-based byte column in the host file.
	Column int

	// EndLine is the 1-based line where the range ends.
	EndLine int

	// EndColumn is the 1-based byte column where the range ends.
	EndColumn int
}

// String formats the diagnostic as path:line:column: severity code: message.
func (d Diagnostic) String() string {
	code := d.Code
	if code != "" {
		code += ": "
	}
	return fmt.Sprintf("%d:%d: %s %s%s", d.Line, d.Column, d.Severity, code, d.Message)
}

// Product describes the compiled output of a non-TypeScript script, for serving and
// for inspection tools.
type Product struct {
	// Lang is the script language, such as "gs".
	Lang string

	// Generation is the content address of the published files.
	Generation string

	// Target is the browser target the page loads.
	Target Target

	// Package is the compiler's package path for the script.
	Package string

	// EntryURL is the URL of the module the generated TypeScript imports.
	EntryURL string

	// Integrity is the SRI hash of the entry module.
	Integrity string

	// NativeModule is the path of the wasm-native module under the store, when a native
	// build produced one.
	NativeModule string

	// UsesWasm reports whether the page loads WebAssembly for this script.
	UsesWasm bool
}

// Result is a compiled client script.
type Result struct {
	// Product describes the generated output; nil for TypeScript and JavaScript.
	Product *Product

	// Script is TypeScript for piko's pipeline: the source itself, or a generated
	// binding module that imports the compiled product.
	Script string

	// Diagnostics lists the problems found.
	Diagnostics []Diagnostic
}

// HasErrors reports whether any diagnostic is an error.
func (r *Result) HasErrors() bool {
	for _, d := range r.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Compiler lowers one client script language to TypeScript.
type Compiler interface {
	// Compile compiles one script. A script with errors returns a Result with error
	// diagnostics and a nil error; the error is for a failure of the compiler itself.
	Compile(ctx context.Context, request *Request) (*Result, error)
}

// CompilerFunc adapts a function to Compiler.
type CompilerFunc func(ctx context.Context, request *Request) (*Result, error)

// Compile calls f.
func (f CompilerFunc) Compile(ctx context.Context, request *Request) (*Result, error) {
	return f(ctx, request)
}

// ErrUnknownLang is returned for a script whose language has no compiler.
var ErrUnknownLang = errors.New("no client-script compiler is registered for this language")

// Registry maps a client language to its compiler. TypeScript and JavaScript are always
// present and pass through unchanged.
type Registry struct {
	compilers map[string]Compiler
	mu        sync.RWMutex
}

// NewRegistry returns a registry with the TypeScript and JavaScript pass-through
// compilers.
func NewRegistry() *Registry {
	return &Registry{compilers: map[string]Compiler{
		sfcparser.LangTS: passThrough{},
		sfcparser.LangJS: passThrough{},
	}}
}

// Register installs compiler for lang, replacing any earlier one.
func (r *Registry) Register(lang string, compiler Compiler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.compilers[strings.ToLower(lang)] = compiler
}

// Unregister removes the compiler for lang. TypeScript and JavaScript stay.
func (r *Registry) Unregister(lang string) {
	lang = strings.ToLower(lang)
	if lang == sfcparser.LangTS || lang == sfcparser.LangJS {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.compilers, lang)
}

// Lookup returns the compiler for lang.
func (r *Registry) Lookup(lang string) (Compiler, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	compiler, ok := r.compilers[strings.ToLower(lang)]
	return compiler, ok
}

// Langs returns the registered languages, sorted.
func (r *Registry) Langs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	langs := make([]string, 0, len(r.compilers))
	for lang := range r.compilers {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	return langs
}

// Compile compiles request with the compiler of its language. A language without a
// compiler is reported as an error diagnostic at the script, so the author learns which
// option to add.
func (r *Registry) Compile(ctx context.Context, request *Request) (*Result, error) {
	lang := request.Lang()
	compiler, ok := r.Lookup(lang)
	if !ok {
		return &Result{Diagnostics: []Diagnostic{{
			Severity: SeverityError,
			Code:     "clientscript.unavailable",
			Message: fmt.Sprintf("%v: lang=%q needs its compiler; for GoScript build the server with piko.sh/piko/gs Option()",
				ErrUnknownLang, lang),
			Line:   request.ContentLocation.Line,
			Column: request.ContentLocation.Column,
		}}}, nil
	}
	return compiler.Compile(ctx, request)
}

// passThrough returns TypeScript and JavaScript unchanged.
type passThrough struct{}

// Compile returns the script itself.
func (passThrough) Compile(_ context.Context, request *Request) (*Result, error) {
	return &Result{Script: request.Content}, nil
}

var defaultRegistry = NewRegistry()

// Default returns the process registry. Options that install a language register into
// it; the component compiler and the page script compiler read from it.
func Default() *Registry {
	return defaultRegistry
}

// ContentOffset returns the byte offset in hostText at which a script's content starts,
// from its 1-based line and byte column. It returns -1 when the location is synthetic
// or the content is not found there verbatim.
func ContentOffset(hostText, content string, location sfcparser.Location) int {
	if location.Line <= 0 {
		return -1
	}
	offset := 0
	for line := 1; line < location.Line; line++ {
		next := strings.IndexByte(hostText[offset:], '\n')
		if next < 0 {
			return -1
		}
		offset += next + 1
	}
	offset += max(location.Column-1, 0)
	if offset <= len(hostText) && strings.HasPrefix(hostText[offset:], content) {
		return offset
	}
	if found := strings.Index(hostText, content); found >= 0 && content != "" {
		return found
	}
	return -1
}

// Position converts a byte offset in text to a 1-based line and byte column.
func Position(text string, offset int) (line, column int) {
	offset = min(max(offset, 0), len(text))
	line = 1 + strings.Count(text[:offset], "\n")
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	return line, offset - lineStart + 1
}

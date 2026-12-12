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

package generator_dto

// VirtualPageInstanceData represents a single virtual page instance produced by
// collection-directive expansion. It is used when generating code for collection pages
// that share a single compiled package; the emitter gates the collection-loading prelude
// on len(request.VirtualInstances) > 0.
type VirtualPageInstanceData struct {
	// InitialProps holds the properties for this instance.
	InitialProps map[string]any

	// Slug identifies the collection item backing this instance. Carried for tooling and
	// direct lookups; at runtime the effective slug comes from the request's path parameter
	// rather than this value.
	Slug string
}

// GenerateRequest encapsulates all the necessary information to process and generate a
// single Piko component file. It is created by an orchestrator (like the GeneratorService
// or a CLI driver) and consumed by the CodeEmitter.
type GenerateRequest struct {
	// SourcePath is the path to the source file for code generation.
	SourcePath string

	// OutputPath is the suggested file path for the generated output.
	OutputPath string

	// PackagePrefix is the package path prefix that filters which packages are processed.
	PackagePrefix string

	// PackageName is the Go package name for the generated file.
	PackageName string

	// BaseDir is the root folder used to work out relative paths.
	BaseDir string

	// HashedName is the hashed component name used as a lookup key in the component
	// registry.
	HashedName string

	// CanonicalGoPackagePath is the fully qualified Go import path for the package.
	CanonicalGoPackagePath string

	// CollectionName specifies the collection name for virtual pages, used by the generated
	// BuildAST to call GetStaticCollectionItem; empty for non-virtual pages.
	CollectionName string

	// CollectionParamName is the URL parameter name (from `p-param`, defaulting to "slug")
	// that the generated BuildAST reads to look up the collection item for the current
	// request, e.g. for `pages/blog/{slug}.pk` with the default param BuildAST reads
	// `r.PathParam("slug")` and passes the value to GetStaticCollectionItem.
	CollectionParamName string

	// ModuleName is the Go module name from go.mod (e.g., a GitHub-hosted module path). Used
	// for @/ alias resolution in dynamic src attributes at runtime.
	ModuleName string

	// VirtualInstances holds virtual page instances for collection pages. Each instance has
	// its own route and data; when non-empty, the generator creates a route-based data
	// registry to serve all instances.
	VirtualInstances []VirtualPageInstanceData

	// Policy is the emission policy the component is emitted under.
	Policy EmissionPolicy

	// IsPage indicates whether the source file is a page entry point.
	IsPage bool

	// IsEmail indicates whether this is an email template.
	IsEmail bool

	// IsPdf indicates whether this is a PDF template.
	IsPdf bool

	// I18nEnabled indicates whether site-wide locale routing is active so <piko:a> emits
	// runtime locale resolution hooks.
	I18nEnabled bool
}

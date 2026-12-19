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

package schemagen_dto

const (
	// PackageSingle is a package generated from one schema file.
	PackageSingle PackageKind = iota

	// PackageLineage is a package generated from consecutive v<N> revision files.
	PackageLineage
)

// PackageKind tells single-schema packages apart from lineages.
type PackageKind uint8

// String returns the lower-case name of the kind.
//
// Returns string which is "single", "lineage" or "unknown".
func (k PackageKind) String() string {
	switch k {
	case PackageSingle:
		return "single"
	case PackageLineage:
		return "lineage"
	default:
		return "unknown"
	}
}

// Source is one schema file that belongs to a package.
type Source struct {
	// Path is the slash-separated path of the file inside the schemas directory.
	Path string

	// Version is the lineage revision number, or zero for a single schema.
	Version uint32
}

// Package is one Go package that Piko generates from schema files.
type Package struct {
	// Directory is the slash-separated directory inside the schemas directory that holds the
	// generated files, such as "order" or "billing/invoice".
	Directory string

	// Name is the Go package name of the generated files.
	Name string

	// ImportPath is the generated package's Go import path, or empty when the module
	// name or the schemas directory's import prefix is unknown.
	ImportPath string

	// Sources lists the schema files, in ascending revision order for a lineage.
	Sources []Source

	// Kind tells a single schema apart from a lineage.
	Kind PackageKind
}

// Latest returns the newest source of the package.
//
// Returns Source which is the last source, or the zero value when there is none.
// Returns bool which is false when the package has no sources.
func (p *Package) Latest() (Source, bool) {
	if p == nil || len(p.Sources) == 0 {
		return Source{}, false
	}
	return p.Sources[len(p.Sources)-1], true
}

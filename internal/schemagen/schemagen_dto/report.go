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

// PackageResult describes what one generation run did to one package.
type PackageResult struct {
	// Sources maps schema paths to the original source bytes when available for diagnostics.
	Sources map[string][]byte

	// Diagnostics lists the package's findings.
	Diagnostics []Diagnostic

	// WrittenFiles lists changed Go files relative to the schemas directory using slash
	// separators.
	WrittenFiles []string

	// PrunedFiles lists removed Go files relative to the schemas directory using slash
	// separators.
	PrunedFiles []string

	// Imports lists sorted, slash-separated paths of direct and indirect imports
	// relative to the schemas directory. The service retains this slice, so callers
	// must leave it unchanged.
	Imports []string

	// Package is the package that was checked.
	Package Package

	// Generated is true when the package's Go code is up to date on disk.
	Generated bool

	// Breaking is true when the schema breaks the contract in the snapshot.
	Breaking bool

	// SnapshotAdvanced is true when the compatibility snapshot was written.
	SnapshotAdvanced bool

	// OptionsRecorded is true when the package's options file was written.
	OptionsRecorded bool

	// OptionsMissing reports that generation skipped the package because required recorded
	// options were missing or invalid.
	OptionsMissing bool

	// Removed reports that cleanup removed generated Go files or the options file from a
	// package with no schemas.
	Removed bool
}

// Changed reports whether the run wrote or removed generated Go files.
//
// Returns bool which is true when Go code on disk changed.
func (r *PackageResult) Changed() bool {
	return len(r.WrittenFiles) > 0 || len(r.PrunedFiles) > 0
}

// Report collects discovery and generation results.
type Report struct {
	// Sources maps discovery diagnostic paths to available schema text.
	Sources map[string][]byte

	// Packages lists checked packages by directory, followed by any removed packages.
	Packages []PackageResult

	// Diagnostics lists discovery and layout findings.
	Diagnostics []Diagnostic
}

// HasErrors reports whether the run found any error.
//
// Returns bool which is true when a discovery or package diagnostic is an error.
func (r *Report) HasErrors() bool {
	if r == nil {
		return false
	}
	if HasErrors(r.Diagnostics) {
		return true
	}
	for index := range r.Packages {
		if HasErrors(r.Packages[index].Diagnostics) {
			return true
		}
	}
	return false
}

// AllDiagnostics collects discovery findings before package findings.
//
// Returns []Diagnostic which holds a copy of the findings or nil when there are none.
func (r *Report) AllDiagnostics() []Diagnostic {
	if r == nil {
		return nil
	}
	total := len(r.Diagnostics)
	for index := range r.Packages {
		total += len(r.Packages[index].Diagnostics)
	}
	if total == 0 {
		return nil
	}
	all := make([]Diagnostic, 0, total)
	all = append(all, r.Diagnostics...)
	for index := range r.Packages {
		all = append(all, r.Packages[index].Diagnostics...)
	}
	return all
}

// AllSources collects source text by path in a new map that shares the original byte
// slices.
//
// Returns map[string][]byte which maps file paths to schema text, or nil when no
// diagnostic carries source text.
func (r *Report) AllSources() map[string][]byte {
	if r == nil {
		return nil
	}
	var all map[string][]byte
	add := func(sources map[string][]byte) {
		for path, content := range sources {
			if all == nil {
				all = make(map[string][]byte, len(sources))
			}
			all[path] = content
		}
	}
	add(r.Sources)
	for index := range r.Packages {
		add(r.Packages[index].Sources)
	}
	return all
}

// GeneratedCount counts the packages whose Go code is up to date on disk.
//
// Returns int which is the number of generated packages.
func (r *Report) GeneratedCount() int {
	if r == nil {
		return 0
	}
	count := 0
	for index := range r.Packages {
		if r.Packages[index].Generated {
			count++
		}
	}
	return count
}

// ChangedPackages lists packages whose generated Go files changed on disk.
//
// The returned packages share their source slices with the report.
//
// Returns []Package which holds every package with written or pruned files.
func (r *Report) ChangedPackages() []Package {
	if r == nil {
		return nil
	}
	var changed []Package
	for index := range r.Packages {
		if r.Packages[index].Changed() {
			changed = append(changed, r.Packages[index].Package)
		}
	}
	return changed
}

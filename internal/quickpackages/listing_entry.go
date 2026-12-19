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

package quickpackages

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
)

var (
	// errListingEntryInvalid reports a persisted listing whose values cannot be restored.
	errListingEntryInvalid = errors.New("the persisted listing holds a value that cannot be restored")
)

// listingModuleKey identifies modules with equal contents so they can share a record.
type listingModuleKey struct {
	// replace is the already interned replacement, or nil.
	replace *export_cache_pwk.ListedModule

	// path is the module path.
	path string

	// version is the module version.
	version string

	// time is the creation time in RFC 3339 form, or empty.
	time string

	// dir is the module directory.
	dir string

	// goMod is the go.mod path.
	goMod string

	// goVersion records the module's Go version.
	goVersion string

	// err is the module error text, or empty.
	err string

	// hasTime is true when the module has a creation time.
	hasTime bool

	// hasError is true when the module has an error.
	hasError bool

	// main is true for the main module.
	main bool

	// indirect is true for an indirect dependency.
	indirect bool
}

// listingEncoder converts a listing and its inputs to the persisted record form.
type listingEncoder struct {
	// byPointer remembers the record made for each module pointer.
	byPointer map[*packages.Module]*export_cache_pwk.ListedModule

	// byValue remembers the record made for each distinct module value.
	byValue map[listingModuleKey]*export_cache_pwk.ListedModule
}

// listingDecoder converts persisted records back to a listing.
type listingDecoder struct {
	// modules remembers the module made for each shared module record.
	modules map[*export_cache_pwk.ListedModule]*packages.Module
}

// encodeListingEntry prepares a package listing and its inputs for storage.
//
// Packages with equal module metadata share one module record.
//
// Takes listed ([]goListPkg) which supplies the go list results.
// Takes inputs (listingInputs) which records the listing's dependencies.
//
// Returns *export_cache_pwk.ListingEntry which shares package maps and slices, directory
// entries and the list of present files with the inputs.
// Returns error when a module time cannot be encoded.
func encodeListingEntry(listed []goListPkg, inputs listingInputs) (*export_cache_pwk.ListingEntry, error) {
	encoder := listingEncoder{
		byPointer: make(map[*packages.Module]*export_cache_pwk.ListedModule),
		byValue:   make(map[listingModuleKey]*export_cache_pwk.ListedModule),
	}
	packagesRecords := make([]export_cache_pwk.ListedPackage, len(listed))
	for index := range listed {
		record, err := encoder.listedPackage(&listed[index])
		if err != nil {
			return nil, err
		}
		packagesRecords[index] = record
	}
	return &export_cache_pwk.ListingEntry{
		Packages:    packagesRecords,
		Files:       encodeRecordedFiles(inputs.Files),
		Stats:       encodeRecordedStats(inputs.Stats),
		Directories: encodeRecordedDirectories(inputs.Directories),
		Present:     inputs.Present,
	}, nil
}

// decodeListingEntry restores a package listing and its inputs.
//
// Takes entry (*export_cache_pwk.ListingEntry) which supplies the cached records.
//
// Returns []goListPkg which shares maps and slices with the package records.
// Returns listingInputs which shares directory entries and the list of present files with
// entry.
// Returns error which wraps errListingEntryInvalid for an invalid module time or unknown
// directory mode.
func decodeListingEntry(entry *export_cache_pwk.ListingEntry) ([]goListPkg, listingInputs, error) {
	decoder := listingDecoder{modules: make(map[*export_cache_pwk.ListedModule]*packages.Module)}
	listed := make([]goListPkg, len(entry.Packages))
	for index := range entry.Packages {
		listedPackage, err := decoder.listedPackage(&entry.Packages[index])
		if err != nil {
			return nil, listingInputs{}, err
		}
		listed[index] = listedPackage
	}
	directories, err := decodeRecordedDirectories(entry.Directories)
	if err != nil {
		return nil, listingInputs{}, err
	}
	return listed, listingInputs{
		Files:       decodeRecordedFiles(entry.Files),
		Stats:       decodeRecordedStats(entry.Stats),
		Directories: directories,
		Present:     entry.Present,
	}, nil
}

// listedPackage prepares one package for storage.
//
// Takes listedPackage (*goListPkg) which supplies the package metadata.
//
// Returns export_cache_pwk.ListedPackage which shares maps and slices with listedPackage.
// Returns error when a module time cannot be encoded.
func (e *listingEncoder) listedPackage(listedPackage *goListPkg) (export_cache_pwk.ListedPackage, error) {
	module, err := e.module(listedPackage.Module)
	if err != nil {
		return export_cache_pwk.ListedPackage{}, err
	}
	var listError *export_cache_pwk.ListedPackageError
	if listedPackage.Error != nil {
		listError = &export_cache_pwk.ListedPackageError{
			Pos:         listedPackage.Error.Pos,
			Err:         listedPackage.Error.Err,
			ImportStack: listedPackage.Error.ImportStack,
		}
	}
	return export_cache_pwk.ListedPackage{
		Module:          module,
		Error:           listError,
		ImportMap:       listedPackage.ImportMap,
		Dir:             listedPackage.Dir,
		ImportPath:      listedPackage.ImportPath,
		Name:            listedPackage.Name,
		GoFiles:         listedPackage.GoFiles,
		CgoFiles:        listedPackage.CgoFiles,
		IgnoredGoFiles:  listedPackage.IgnoredGoFiles,
		CompiledGoFiles: listedPackage.CompiledGoFiles,
		EmbedFiles:      listedPackage.EmbedFiles,
		Imports:         listedPackage.Imports,
		DepOnly:         listedPackage.DepOnly,
		Standard:        listedPackage.Standard,
	}, nil
}

// module interns the record of a module and its replacement.
//
// Takes module (*packages.Module) which is the module, or nil.
//
// Returns *export_cache_pwk.ListedModule which is the shared record, or nil.
// Returns error when the module's time cannot be encoded.
func (e *listingEncoder) module(module *packages.Module) (*export_cache_pwk.ListedModule, error) {
	if module == nil {
		return nil, nil
	}
	if record, found := e.byPointer[module]; found {
		return record, nil
	}
	replace, err := e.module(module.Replace)
	if err != nil {
		return nil, err
	}
	key, err := moduleKey(module, replace)
	if err != nil {
		return nil, err
	}
	record, found := e.byValue[key]
	if !found {
		record = moduleRecord(&key)
		e.byValue[key] = record
	}
	e.byPointer[module] = record
	return record, nil
}

// listedPackage restores a package from a cached listing.
//
// Takes record (*export_cache_pwk.ListedPackage) which supplies the package metadata.
//
// Returns goListPkg which shares maps and slices with record.
// Returns error when a module time cannot be parsed.
func (d *listingDecoder) listedPackage(record *export_cache_pwk.ListedPackage) (goListPkg, error) {
	module, err := d.module(record.Module)
	if err != nil {
		return goListPkg{}, err
	}
	var listError *goListError
	if record.Error != nil {
		listError = &goListError{Pos: record.Error.Pos, Err: record.Error.Err, ImportStack: record.Error.ImportStack}
	}
	return goListPkg{
		Module:          module,
		Error:           listError,
		ImportMap:       record.ImportMap,
		Dir:             record.Dir,
		ImportPath:      record.ImportPath,
		Name:            record.Name,
		GoFiles:         record.GoFiles,
		CgoFiles:        record.CgoFiles,
		IgnoredGoFiles:  record.IgnoredGoFiles,
		CompiledGoFiles: record.CompiledGoFiles,
		EmbedFiles:      record.EmbedFiles,
		Imports:         record.Imports,
		DepOnly:         record.DepOnly,
		Standard:        record.Standard,
	}, nil
}

// module restores a module and its replacements from a cached listing.
//
// Takes record (*export_cache_pwk.ListedModule) which supplies the module metadata, or
// nil.
//
// Returns *packages.Module which is shared by all uses of record, or nil for a nil
// record.
// Returns error which wraps errListingEntryInvalid when a module time cannot be parsed.
func (d *listingDecoder) module(record *export_cache_pwk.ListedModule) (*packages.Module, error) {
	if record == nil {
		return nil, nil
	}
	if module, found := d.modules[record]; found {
		return module, nil
	}
	replace, err := d.module(record.Replace)
	if err != nil {
		return nil, err
	}
	module := &packages.Module{
		Path:      record.Path,
		Version:   record.Version,
		Replace:   replace,
		Time:      nil,
		Main:      record.Main,
		Indirect:  record.Indirect,
		Dir:       record.Dir,
		GoMod:     record.GoMod,
		GoVersion: record.GoVersion,
		Error:     nil,
	}
	if record.Time != nil {
		var created time.Time
		if err := created.UnmarshalText([]byte(*record.Time)); err != nil {
			return nil, fmt.Errorf("%w: module %s time: %w", errListingEntryInvalid, record.Path, err)
		}
		module.Time = &created
	}
	if record.Error != nil {
		module.Error = &packages.ModuleError{Err: *record.Error}
	}
	d.modules[record] = module
	return module, nil
}

// moduleKey builds a comparable key for a module and its replacement.
//
// Takes module (*packages.Module) which supplies the module metadata.
// Takes replace (*export_cache_pwk.ListedModule) which identifies the shared replacement
// record, or nil.
//
// Returns listingModuleKey which distinguishes absent times and errors from empty fields.
// Returns error when the module time cannot be encoded.
func moduleKey(module *packages.Module, replace *export_cache_pwk.ListedModule) (listingModuleKey, error) {
	key := listingModuleKey{
		replace:   replace,
		path:      module.Path,
		version:   module.Version,
		dir:       module.Dir,
		goMod:     module.GoMod,
		goVersion: module.GoVersion,
		time:      "",
		err:       "",
		hasTime:   false,
		hasError:  false,
		main:      module.Main,
		indirect:  module.Indirect,
	}
	if module.Time != nil {
		text, err := module.Time.MarshalText()
		if err != nil {
			return listingModuleKey{}, fmt.Errorf("encoding the time of module %s: %w", module.Path, err)
		}
		key.time = string(text)
		key.hasTime = true
	}
	if module.Error != nil {
		key.err = module.Error.Err
		key.hasError = true
	}
	return key, nil
}

// moduleRecord restores module metadata from a listing key.
//
// Takes key (*listingModuleKey) which identifies the module and any replacement.
//
// Returns *export_cache_pwk.ListedModule which omits absent time and error fields.
func moduleRecord(key *listingModuleKey) *export_cache_pwk.ListedModule {
	record := &export_cache_pwk.ListedModule{
		Replace:   key.replace,
		Time:      nil,
		Error:     nil,
		Path:      key.path,
		Version:   key.version,
		Dir:       key.dir,
		GoMod:     key.goMod,
		GoVersion: key.goVersion,
		Main:      key.main,
		Indirect:  key.indirect,
	}
	if key.hasTime {
		record.Time = new(key.time)
	}
	if key.hasError {
		record.Error = new(key.err)
	}
	return record
}

// encodeRecordedFiles copies file digests into a listing.
//
// Takes files ([]recordedFile) which lists the files checked for changes.
//
// Returns []export_cache_pwk.RecordedFile which preserves each path, digest and presence
// flag.
func encodeRecordedFiles(files []recordedFile) []export_cache_pwk.RecordedFile {
	records := make([]export_cache_pwk.RecordedFile, len(files))
	for index, file := range files {
		records[index] = export_cache_pwk.RecordedFile{Path: file.Path, Digest: file.Digest, Present: file.Present}
	}
	return records
}

// decodeRecordedFiles restores file digests from a listing.
//
// Takes records ([]export_cache_pwk.RecordedFile) which lists the cached file metadata.
//
// Returns []recordedFile which holds the digests and presence flags, or nil for no files.
func decodeRecordedFiles(records []export_cache_pwk.RecordedFile) []recordedFile {
	if len(records) == 0 {
		return nil
	}
	files := make([]recordedFile, len(records))
	for index, record := range records {
		files[index] = recordedFile{Path: record.Path, Digest: record.Digest, Present: record.Present}
	}
	return files
}

// encodeRecordedStats copies file sizes and modification times into a listing.
//
// Takes stats ([]recordedStat) which supplies the file metadata.
//
// Returns []export_cache_pwk.RecordedStat which preserves the input order.
func encodeRecordedStats(stats []recordedStat) []export_cache_pwk.RecordedStat {
	records := make([]export_cache_pwk.RecordedStat, len(stats))
	for index, stat := range stats {
		records[index] = export_cache_pwk.RecordedStat{Path: stat.Path, ModTime: stat.ModTime, Size: stat.Size}
	}
	return records
}

// decodeRecordedStats restores file sizes and modification times from a listing.
//
// Takes records ([]export_cache_pwk.RecordedStat) which lists the cached file metadata.
//
// Returns []recordedStat which holds the metadata in input order, or nil for no files.
func decodeRecordedStats(records []export_cache_pwk.RecordedStat) []recordedStat {
	if len(records) == 0 {
		return nil
	}
	stats := make([]recordedStat, len(records))
	for index, record := range records {
		stats[index] = recordedStat{Path: record.Path, ModTime: record.ModTime, Size: record.Size}
	}
	return stats
}

// encodeRecordedDirectories prepares directory snapshots for storage.
//
// Takes directories ([]recordedDirectory) which supplies the snapshots.
//
// Returns []export_cache_pwk.RecordedDirectory which shares entry names and copies source
// metadata.
func encodeRecordedDirectories(directories []recordedDirectory) []export_cache_pwk.RecordedDirectory {
	records := make([]export_cache_pwk.RecordedDirectory, len(directories))
	for index := range directories {
		directory := &directories[index]
		sources := make([]export_cache_pwk.RecordedSource, len(directory.Sources))
		for sourceIndex, source := range directory.Sources {
			sources[sourceIndex] = export_cache_pwk.RecordedSource{
				Name:    source.Name,
				ModTime: source.ModTime,
				Size:    source.Size,
				Header:  source.Header,
			}
		}
		records[index] = export_cache_pwk.RecordedDirectory{
			Path:    directory.Path,
			Entries: directory.Entries,
			Sources: sources,
			Mode:    export_cache_pwk.RecordMode(directory.Mode),
		}
	}
	return records
}

// decodeRecordedDirectories restores directory snapshots from a listing.
//
// Takes records ([]export_cache_pwk.RecordedDirectory) which supplies the snapshots.
//
// Returns []recordedDirectory which shares entry names with records, or nil for no
// directories.
// Returns error which wraps errListingEntryInvalid for an unknown directory mode.
func decodeRecordedDirectories(records []export_cache_pwk.RecordedDirectory) ([]recordedDirectory, error) {
	if len(records) == 0 {
		return nil, nil
	}
	directories := make([]recordedDirectory, len(records))
	for index := range records {
		record := &records[index]
		if record.Mode > export_cache_pwk.RecordModeFullContent {
			return nil, fmt.Errorf("%w: directory %s has record mode %d", errListingEntryInvalid, record.Path, record.Mode)
		}
		var sources []recordedSource
		if len(record.Sources) > 0 {
			sources = make([]recordedSource, len(record.Sources))
			for sourceIndex, source := range record.Sources {
				sources[sourceIndex] = recordedSource{
					Name:    source.Name,
					ModTime: source.ModTime,
					Size:    source.Size,
					Header:  source.Header,
				}
			}
		}
		directories[index] = recordedDirectory{
			Path:    record.Path,
			Entries: record.Entries,
			Sources: sources,
			Mode:    recordMode(record.Mode),
		}
	}
	return directories, nil
}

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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
)

func TestListingEntryRoundTrip(t *testing.T) {
	t.Parallel()

	listed, inputs := testListing()
	entry, err := encodeListingEntry(listed, inputs)
	require.NoError(t, err)

	listingEntryDefault.Ensure()
	frame, err := export_cache_pwk.EncodeListingEntry(nil, entry)
	require.NoError(t, err)
	view, err := export_cache_pwk.OpenListingEntry(frame, nil)
	require.NoError(t, err)
	decoded := view.Decode()

	restoredListing, restoredInputs, err := decodeListingEntry(&decoded)
	require.NoError(t, err)
	assert.Equal(t, listed, restoredListing)
	assert.Equal(t, inputs, restoredInputs)
	assert.Same(t, restoredListing[0].Module, restoredListing[1].Module,
		"packages of one module share it after a round trip")
}

func TestListingEntrySharesEqualModules(t *testing.T) {
	t.Parallel()

	listed, inputs := testListing()
	listed[1].Module = new(*listed[0].Module)

	entry, err := encodeListingEntry(listed, inputs)
	require.NoError(t, err)

	assert.Same(t, entry.Packages[0].Module, entry.Packages[1].Module)
	assert.NotSame(t, entry.Packages[0].Module, entry.Packages[2].Module)
}

func TestListingEntryRejectsInvalidValues(t *testing.T) {
	t.Parallel()

	entry := &export_cache_pwk.ListingEntry{
		Packages: []export_cache_pwk.ListedPackage{{Module: &export_cache_pwk.ListedModule{Path: "m", Time: new("not a time")}}},
	}
	_, _, err := decodeListingEntry(entry)
	require.ErrorIs(t, err, errListingEntryInvalid)

	entry = &export_cache_pwk.ListingEntry{
		Directories: []export_cache_pwk.RecordedDirectory{{Path: "/d", Mode: export_cache_pwk.RecordMode(9)}},
	}
	_, _, err = decodeListingEntry(entry)
	require.ErrorIs(t, err, errListingEntryInvalid)
}

func TestListingEntryEmptyInputsStayNil(t *testing.T) {
	t.Parallel()

	entry, err := encodeListingEntry(nil, listingInputs{})
	require.NoError(t, err)
	listed, inputs, err := decodeListingEntry(entry)
	require.NoError(t, err)
	assert.Empty(t, listed)
	assert.Equal(t, listingInputs{}, inputs)
}

func testListingEntry(t *testing.T) *export_cache_pwk.ListingEntry {
	t.Helper()

	listed, inputs := testListing()
	entry, err := encodeListingEntry(listed, inputs)
	require.NoError(t, err)
	return entry
}

func testListing() ([]goListPkg, listingInputs) {
	created := time.Date(2026, 3, 4, 5, 6, 7, 8, time.FixedZone("", 3600))
	replacement := &packages.Module{Path: "example.com/fork", Version: "v1.0.1", Dir: "/fork"}
	module := &packages.Module{
		Path:      "example.com/lib",
		Version:   "v1.0.0",
		Replace:   replacement,
		Time:      &created,
		Indirect:  true,
		Dir:       "/mod/lib",
		GoMod:     "/mod/lib/go.mod",
		GoVersion: "1.27",
		Error:     &packages.ModuleError{Err: "module trouble"},
	}
	main := &packages.Module{Path: "example.com/app", Main: true, Dir: "/app"}
	listed := []goListPkg{
		{
			Module:          module,
			ImportMap:       map[string]string{"a": "b"},
			Dir:             "/mod/lib/x",
			ImportPath:      "example.com/lib/x",
			Name:            "x",
			GoFiles:         []string{"x.go"},
			CompiledGoFiles: []string{"x.go"},
			Imports:         []string{"fmt"},
			DepOnly:         true,
		},
		{Module: module, Dir: "/mod/lib/y", ImportPath: "example.com/lib/y", Name: "y", GoFiles: []string{"y.go"}},
		{
			Module:         main,
			Error:          &goListError{Pos: "a.go:1", Err: "bad", ImportStack: []string{"example.com/app"}},
			Dir:            "/app",
			ImportPath:     "example.com/app",
			Name:           "main",
			CgoFiles:       []string{"c.go"},
			IgnoredGoFiles: []string{"z_windows.go"},
			EmbedFiles:     []string{"static/a.txt"},
		},
		{Dir: "/goroot/src/fmt", ImportPath: "fmt", Name: "fmt", Standard: true},
	}
	inputs := listingInputs{
		Files: []recordedFile{{Path: "/app/go.mod", Digest: 42, Present: true}, {Path: "/app/go.work"}},
		Stats: []recordedStat{{Path: "/goroot/VERSION", ModTime: 7, Size: 12}},
		Directories: []recordedDirectory{
			{Path: "/app", Entries: []string{"a.go", "static"}, Sources: []recordedSource{{Name: "a.go", ModTime: 1, Size: 2, Header: 3}}, Mode: recordAllEntries},
			{Path: "/mod/lib/x", Entries: []string{"x.go"}, Mode: recordFullContent},
		},
		Present: []string{"/cache/cgo.go"},
	}
	return listed, inputs
}

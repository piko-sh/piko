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

package wasm_data

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetStdlibPackages_ServesTheEmbeddedBundle(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	packages, err := GetStdlibPackages()
	require.NoError(t, err)
	require.NotNil(t, packages)

	again, err := GetStdlibPackages()
	require.NoError(t, err)
	assert.Same(t, packages, again, "the bundle is opened once")

	pkg, found := packages.Lookup(ctx, "fmt")
	require.True(t, found)
	assert.Equal(t, "fmt", pkg.Name)
	assert.Contains(t, slices.Collect(packages.Paths()), "strings")
}

func TestGetStdlibPackageList_ListsTheBundledPackages(t *testing.T) {
	t.Parallel()

	list := GetStdlibPackageList()

	assert.Equal(t, DefaultStdlibPackages, list)
	assert.Contains(t, list, "fmt")
	assert.Contains(t, list, "net/http")
}

func FuzzOpenStdlib(f *testing.F) {
	ctx := f.Context()
	f.Add(StdlibBundle)
	f.Add([]byte{})
	f.Add([]byte("not a periwinkle stdlib bundle"))

	f.Fuzz(func(t *testing.T, data []byte) {
		packages, err := openStdlib(data)
		if err != nil {
			if packages != nil {
				t.Fatalf("failed openStdlib returned non-nil package set: %v", err)
			}
			return
		}
		for path := range packages.Paths() {
			_, _ = packages.Lookup(ctx, path)
		}
	})
}

func TestOpenStdlib(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		wantErr string
		data    []byte
	}{
		{name: "empty data", data: nil, wantErr: errStdlibBundleEmpty.Error()},
		{name: "corrupt data", data: []byte("not a periwinkle frame"), wantErr: "failed to open stdlib bundle"},
		{name: "truncated bundle", data: StdlibBundle[:len(StdlibBundle)/2], wantErr: "failed to open stdlib bundle"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			packages, err := openStdlib(testCase.data)

			require.ErrorContains(t, err, testCase.wantErr)
			assert.Nil(t, packages)
		})
	}
}

func TestOpenStdlib_OpensTheEmbeddedBundle(t *testing.T) {
	t.Parallel()

	packages, err := openStdlib(StdlibBundle)

	require.NoError(t, err)
	_, found := packages.Handle("context")
	assert.True(t, found)
}

func TestOpenStdlibPackages(t *testing.T) {
	t.Parallel()

	cached, err := GetStdlibPackages()
	require.NoError(t, err)

	embedded, err := OpenStdlibPackages(StdlibBundle)
	require.NoError(t, err)
	assert.Same(t, cached, embedded, "the embedded bundle is served from the cache")

	copied := append([]byte(nil), StdlibBundle...)
	opened, err := OpenStdlibPackages(copied)
	require.NoError(t, err)
	require.NotNil(t, opened)
	assert.NotSame(t, cached, opened, "other bytes are opened, not served from the cache")

	_, err = OpenStdlibPackages(nil)
	require.ErrorIs(t, err, errStdlibBundleEmpty)

	_, err = OpenStdlibPackages([]byte("not a bundle"))
	require.Error(t, err)
}

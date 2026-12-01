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

package sourceset_domain

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStampTableForgetBeneath(t *testing.T) {
	t.Parallel()

	stamped := []string{"/p/a.go", "/p/x/b.go", "/p/x/y/c.go", "/p/x/y/d.go", "/p/z/e.go", "/q/f.go"}
	testCases := []struct {
		name        string
		path        string
		wantDropped uint64
		wantKept    []string
	}{
		{name: "a file forgets only itself", path: "/p/x/b.go", wantDropped: 1, wantKept: []string{"/p/a.go", "/p/x/y/c.go", "/p/x/y/d.go", "/p/z/e.go", "/q/f.go"}},
		{name: "a directory forgets its whole subtree", path: "/p/x", wantDropped: 3, wantKept: []string{"/p/a.go", "/p/z/e.go", "/q/f.go"}},
		{name: "a root forgets everything beneath it", path: "/p", wantDropped: 5, wantKept: []string{"/q/f.go"}},
		{name: "an unstamped path forgets nothing", path: "/p/new.go", wantDropped: 0, wantKept: stamped},
		{name: "a sibling with a shared prefix is not beneath", path: "/p/x/y/c", wantDropped: 0, wantKept: stamped},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			table := newStampTable()
			for index, path := range stamped {
				table.set(path, uint64(index))
			}

			dropped := table.forgetBeneath(testCase.path)

			assert.Equal(t, testCase.wantDropped, dropped)
			assert.ElementsMatch(t, testCase.wantKept, slices.Collect(maps.Keys(table.stamps)))
			for _, path := range testCase.wantKept {
				_, ok := table.get(path)
				assert.True(t, ok, path)
			}
		})
	}
}

func TestStampTableDropsEmptyDirectories(t *testing.T) {
	t.Parallel()

	table := newStampTable()
	table.set("/p/x/y/c.go", 1)
	table.set("/p/x/y/c.go", 2)

	stamp, _ := table.get("/p/x/y/c.go")
	assert.Equal(t, uint64(2), stamp)
	assert.True(t, table.forget("/p/x/y/c.go"))
	assert.False(t, table.forget("/p/x/y/c.go"))

	assert.Empty(t, table.filesByDirectory)
	assert.Empty(t, table.subdirectories, "no directory index outlives its last stamped file")
	assert.Equal(t, 0, table.len())

	table.set("/p/a.go", 1)
	table.clear()
	assert.Equal(t, 0, table.len())
	assert.Empty(t, table.subdirectories)
}

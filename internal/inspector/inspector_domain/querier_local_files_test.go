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

package inspector_domain

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalFileSourceConcurrentFirstReadsAgree(t *testing.T) {
	t.Parallel()

	source := newLazyLocalFiles(map[string][]byte{"a.go": []byte("package a\n"), "broken.go": []byte("package")})
	results := make([]bool, 8)
	files := make(chan any, 8)
	var group sync.WaitGroup
	for index := range results {
		group.Go(func() {
			file, ok := source.file("a.go")
			results[index] = ok
			files <- file
		})
	}
	group.Wait()
	close(files)

	first, ok := source.file("a.go")
	require.True(t, ok)
	for file := range files {
		assert.Same(t, first, file)
	}
	_, ok = source.file("broken.go")
	assert.False(t, ok)
	_, ok = source.file("broken.go")
	assert.False(t, ok)
	_, ok = source.file("missing.go")
	assert.False(t, ok)
	var nilSource *localFileSource
	_, ok = nilSource.file("a.go")
	assert.False(t, ok)
}

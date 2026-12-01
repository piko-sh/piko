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

package annotator_domain

import (
	"context"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
)

type dirtyReportingReader struct {
	dirty map[string]struct{}
	known bool
}

func (*dirtyReportingReader) ReadFile(context.Context, string) ([]byte, error) { return nil, nil }

func (r *dirtyReportingReader) DirtyFiles() (map[string]struct{}, bool) { return r.dirty, r.known }

func TestGoFilesForOverlay(t *testing.T) {
	t.Parallel()

	files := map[string][]byte{"/p/a.go": []byte("package p"), "/p/b.go": []byte("package p")}

	assert.Equal(t, files, goFilesForOverlay(&mockFSReader{files: nil}, files), "a reader that cannot tell keeps every file")
	assert.Equal(t, files, goFilesForOverlay(&dirtyReportingReader{dirty: nil, known: false}, files))
	assert.Empty(t, goFilesForOverlay(&dirtyReportingReader{dirty: nil, known: true}, files), "a disk reader keeps none")
	assert.Equal(t, map[string][]byte{"/p/b.go": []byte("package p")},
		goFilesForOverlay(&dirtyReportingReader{dirty: map[string]struct{}{"/p/b.go": {}}, known: true}, files))
}

func (*dirtyReportingReader) StatFile(context.Context, string) (fs.FileInfo, error) {
	return nil, fs.ErrNotExist
}

func TestGoSourceDigestFollowsPathsAndContent(t *testing.T) {
	t.Parallel()

	base := goSourceDigest(map[string][]byte{"/p/a.go": []byte("one")})

	assert.Equal(t, base, goSourceDigest(map[string][]byte{"/p/a.go": []byte("one")}))
	assert.NotEqual(t, base, goSourceDigest(map[string][]byte{"/p/a.go": []byte("two")}))
	assert.NotEqual(t, base, goSourceDigest(map[string][]byte{"/p/b.go": []byte("one")}))
}

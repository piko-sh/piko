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

package lifecycle_domain

import (
	"context"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
)

type panickingSeedSink struct {
	*recordingSeedSink
}

func (panickingSeedSink) SeedFile(context.Context, SeedFile) {
	panic("registry exploded")
}

func TestWalkAndSeed_APanickingSeedFailsTheFileInsteadOfVanishing(t *testing.T) {
	t.Parallel()

	fileSystem := NewMockFileSystem()
	fileSystem.AddFile("/project/assets/logo.svg", []byte("<svg/>"))
	seeder := NewAssetSeeder(AssetSeederDependencies{FileSystem: fileSystem})
	sink := panickingSeedSink{recordingSeedSink: newRecordingSeedSink()}

	assert.NotPanics(t, func() {
		seeder.walkAndSeed(t.Context(), "/project/assets", SeedPlan{Workers: 2}, sink, func(absPath string, _ fs.DirEntry) (SeedFile, bool) {
			return SeedFile{AbsPath: absPath}, true
		})
	})

	assert.Equal(t, []string{"/project/assets/logo.svg"}, sink.walkErrors, "the panic is reported as a failure, which fails the build")
}

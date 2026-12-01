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
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSessionExportDataMissingChecksABoundedWindowInTurn(t *testing.T) {
	t.Parallel()

	exportFiles := make([]string, maxExportFilesCheckedPerReload+10)
	for index := range exportFiles {
		exportFiles[index] = fmt.Sprintf("export-%03d", index)
	}
	var statted []string
	missing := ""
	session := &Session{
		exportFiles: exportFiles,
		statFile: func(name string) (os.FileInfo, error) {
			statted = append(statted, name)
			if name == missing {
				return nil, os.ErrNotExist
			}
			return fakeFileInfo{}, nil
		},
	}

	assert.False(t, session.exportDataMissing())
	assert.Len(t, statted, maxExportFilesCheckedPerReload)

	missing = exportFiles[len(exportFiles)-1]
	assert.True(t, session.exportDataMissing(), "the next window reaches the files the first one left")
	assert.False(t, (&Session{}).exportDataMissing())
}

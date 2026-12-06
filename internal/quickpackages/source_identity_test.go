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
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
)

type fakeFileInfo struct {
	modTime time.Time
	size    int64
}

func (fakeFileInfo) Name() string            { return "file.go" }
func (info fakeFileInfo) Size() int64        { return info.size }
func (fakeFileInfo) Mode() fs.FileMode       { return 0o600 }
func (info fakeFileInfo) ModTime() time.Time { return info.modTime }
func (fakeFileInfo) IsDir() bool             { return false }
func (fakeFileInfo) Sys() any                { return nil }

func TestDiskIdentityTrustsOnlyAStatOlderThanTheRacyWindow(t *testing.T) {
	t.Parallel()

	statTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	content := []byte("package a\n")
	testCases := []struct {
		info  os.FileInfo
		name  string
		trust bool
	}{
		{name: "old modification", info: fakeFileInfo{modTime: statTime.Add(-time.Minute), size: int64(len(content))}, trust: true},
		{name: "modification within the racy window", info: fakeFileInfo{modTime: statTime.Add(-time.Second), size: int64(len(content))}, trust: false},
		{name: "size differs from the content", info: fakeFileInfo{modTime: statTime.Add(-time.Minute), size: 1}, trust: false},
		{name: "no stat", info: nil, trust: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			identity := diskIdentity(content, testCase.info, statTime)
			assert.Equal(t, xxhash.Sum64(content), identity.hash)
			assert.Equal(t, testCase.trust, identity.trustStat)
		})
	}
}

func TestFileIdentitySameStatNeedsATrustedUnchangedStat(t *testing.T) {
	t.Parallel()

	modTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	identity := fileIdentity{modTime: modTime, size: 10, hash: 1, trustStat: true}
	assert.True(t, identity.sameStat(fakeFileInfo{modTime: modTime, size: 10}))
	assert.False(t, identity.sameStat(fakeFileInfo{modTime: modTime.Add(time.Nanosecond), size: 10}))
	assert.False(t, identity.sameStat(fakeFileInfo{modTime: modTime, size: 11}))
	identity.trustStat = false
	assert.False(t, identity.sameStat(fakeFileInfo{modTime: modTime, size: 10}))
}

func TestSourceRecorderSnapshotIsACopy(t *testing.T) {
	t.Parallel()

	recorder := newSourceRecorder()
	recorder.record("a.go", contentIdentity([]byte("a")))
	snapshot := recorder.snapshot()
	recorder.record("b.go", contentIdentity([]byte("b")))

	assert.Len(t, snapshot, 1)
	assert.Equal(t, map[string]uint64{"a.go": xxhash.Sum64String("a"), "b.go": xxhash.Sum64String("b")}, sourceHashes(recorder.snapshot()))
}

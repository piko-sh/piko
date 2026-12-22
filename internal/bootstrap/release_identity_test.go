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

package bootstrap

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReleaseIDFromBuildHash(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		override string
		hash     string
		want     string
	}{
		{name: "an override wins", override: "rel-1", hash: "abc123:true", want: "rel-1"},
		{name: "a clean build uses the revision", hash: "abc123:false", want: "abc123"},
		{name: "a build with uncommitted changes is marked dirty", hash: "abc123:true", want: "abc123-dirty"},
		{name: "a revision without a modified flag", hash: "abc123:", want: "abc123"},
		{name: "no VCS stamp is unversioned", hash: "", want: unversionedReleaseID},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, releaseIDFromBuildHash(testCase.override, testCase.hash))
		})
	}
}

func TestAppBuildHashFromBuildInfo(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		settings []debug.BuildSetting
		name     string
		want     string
	}{
		{name: "no VCS stamp", want: ""},
		{
			name:     "a revision and modified flag",
			settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc123"}, {Key: "vcs.modified", Value: "true"}},
			want:     "abc123:true",
		},
		{name: "a modified flag without a revision", settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}, want: ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, appBuildHashFromBuildInfo(&debug.BuildInfo{Settings: testCase.settings}))
		})
	}
}

func TestBuildReleaseIdentityUsesTheOverride(t *testing.T) {
	t.Parallel()

	release, _ := buildReleaseIdentity("rel-explicit")

	assert.Equal(t, "rel-explicit", release)
}

func TestBuildReleaseIdentity_PrefersOverride(t *testing.T) {
	release, _ := buildReleaseIdentity("release-7")

	assert.Equal(t, "release-7", release)
}

func TestBuildReleaseIdentity_FallsBackWithoutOverride(t *testing.T) {
	release, hash := buildReleaseIdentity("")

	assert.NotEmpty(t, release)
	if hash == "" {
		assert.Equal(t, unversionedReleaseID, release)
	}
}

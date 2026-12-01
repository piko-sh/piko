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
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/esbuild/config"
)

func TestAnnotatorProfiles(t *testing.T) {
	t.Parallel()

	defaults := DefaultAnnotatorProfile(slog.LevelInfo, true, "/tmp/logs")

	testCases := []struct {
		profile       AnnotatorProfile
		name          string
		wantLoader    config.Loader
		wantLevel     slog.Level
		wantMinified  bool
		wantDebugLogs bool
	}{
		{name: "default", profile: defaults, wantLoader: config.LoaderLocalCSS, wantLevel: slog.LevelInfo, wantMinified: true, wantDebugLogs: true},
		{name: "playground", profile: PlaygroundAnnotatorProfile(), wantLoader: config.LoaderCSS, wantLevel: slog.LevelWarn, wantMinified: false, wantDebugLogs: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.wantLoader, testCase.profile.CSSLoader)
			assert.Equal(t, testCase.wantLevel, testCase.profile.CompilationLogLevel)
			assert.Equal(t, testCase.wantMinified, testCase.profile.CSSOptions != nil && testCase.profile.CSSOptions.MinifyWhitespace)
			assert.Equal(t, testCase.wantDebugLogs, testCase.profile.EnableDebugLogFiles)
			assert.NotNil(t, testCase.profile.NewCSSProcessor(nil))
		})
	}
}

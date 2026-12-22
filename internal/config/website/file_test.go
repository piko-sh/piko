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

package website

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/json"
	"piko.sh/piko/internal/config"
	"piko.sh/safedisk"
)

func TestResolveWebsiteConfig(t *testing.T) {
	t.Parallel()

	fileConfig := `{"name":"File Site","i18n":{"defaultLocale":"en","strategy":"prefix","locales":["en","fr"]}}`
	programmatic := config.WebsiteConfig{Name: "Code Site", I18n: config.I18nConfig{DefaultLocale: "de", Strategy: "prefix_except_default", Locales: []string{"de", "en"}}}

	testCases := []struct {
		programmatic *config.WebsiteConfig
		files        map[string]string
		readErr      error
		want         config.WebsiteConfig
		name         string
		wantErr      string
		wantRead     bool
	}{
		{
			name:         "programmatic configuration wins over config.json",
			programmatic: &programmatic,
			files:        map[string]string{FileName: fileConfig},
			want:         programmatic,
			wantRead:     false,
		},
		{
			name:     "config.json supplies the configuration when none is programmatic",
			files:    map[string]string{FileName: fileConfig},
			want:     config.WebsiteConfig{Name: "File Site", I18n: config.I18nConfig{DefaultLocale: "en", Strategy: "prefix", Locales: []string{"en", "fr"}}},
			wantRead: true,
		},
		{
			name:     "no configuration gives the empty configuration",
			files:    map[string]string{},
			want:     config.WebsiteConfig{},
			wantRead: true,
		},
		{
			name:     "malformed config.json fails",
			files:    map[string]string{FileName: `{"i18n":`},
			wantErr:  "parsing config.json",
			wantRead: true,
		},
		{
			name:     "config.json with an unknown strategy fails",
			files:    map[string]string{FileName: `{"i18n":{"strategy":"sideways"}}`},
			wantErr:  "invalid website configuration",
			wantRead: true,
		},
		{
			name:     "config.json with an unsafe locale fails",
			files:    map[string]string{FileName: `{"i18n":{"locales":["en/../x"]}}`},
			wantErr:  "invalid website configuration",
			wantRead: true,
		},
		{
			name:         "an invalid programmatic configuration fails",
			programmatic: &config.WebsiteConfig{I18n: config.I18nConfig{Strategy: "sideways"}},
			wantErr:      "invalid website configuration",
			wantRead:     false,
		},
		{
			name:     "unreadable config.json fails",
			readErr:  errors.New("permission denied"),
			wantErr:  "reading config.json",
			wantRead: true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
			t.Cleanup(func() { require.NoError(t, sandbox.Close()) })
			for name, content := range tc.files {
				sandbox.AddFile(name, []byte(content))
			}
			sandbox.ReadFileLimitErr = tc.readErr

			got, err := Resolve(t.Context(), tc.programmatic, sandbox)

			assert.Equal(t, tc.wantRead, sandbox.CallCounts["ReadFileLimit"] > 0)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestResolveWebsiteConfig_BoundsTheRead(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	t.Cleanup(func() { require.NoError(t, sandbox.Close()) })
	sandbox.AddFile(FileName, []byte(`{"name":"`+strings.Repeat("x", 64)+`"}`))

	_, err := Resolve(t.Context(), nil, sandbox, WithMaxBytes(32))
	require.ErrorIs(t, err, ErrTooLarge)

	got, err := Resolve(t.Context(), nil, sandbox, WithMaxBytes(128))
	require.NoError(t, err)
	assert.Len(t, got.Name, 64)

	_, err = Resolve(t.Context(), nil, sandbox, WithMaxBytes(0))
	require.ErrorIs(t, err, errInvalidLimit)
}

func TestValidateWebsiteConfig(t *testing.T) {
	t.Parallel()

	require.NoError(t, Validate(config.WebsiteConfig{}))
	require.NoError(t, Validate(config.WebsiteConfig{I18n: config.I18nConfig{Strategy: "prefix", Locales: []string{"en", "fr-CA"}}}))
	require.ErrorIs(t, Validate(config.WebsiteConfig{I18n: config.I18nConfig{Strategy: "sideways"}}), ErrInvalid)
	require.ErrorIs(t, Validate(config.WebsiteConfig{I18n: config.I18nConfig{Locales: []string{"../x"}}}), ErrInvalid)
}

func TestWebsiteConfigFingerprint(t *testing.T) {
	t.Parallel()

	empty, err := Fingerprint(config.WebsiteConfig{})
	require.NoError(t, err)
	assert.Empty(t, empty, "the empty configuration has no fingerprint")

	themed := config.WebsiteConfig{Name: "Site", Theme: map[string]string{"b": "2", "a": "1", "c": "3", "d": "4"}}
	first, err := Fingerprint(themed)
	require.NoError(t, err)
	for range 20 {
		again, againErr := Fingerprint(config.WebsiteConfig{Name: "Site", Theme: map[string]string{"d": "4", "c": "3", "b": "2", "a": "1"}})
		require.NoError(t, againErr)
		assert.Equal(t, first, again, "map order does not change the fingerprint")
	}
	assert.Len(t, first, 64)

	renamed, err := Fingerprint(config.WebsiteConfig{Name: "Other", Theme: themed.Theme})
	require.NoError(t, err)
	assert.NotEqual(t, first, renamed)
}

func TestCollectUnknownKeys(t *testing.T) {
	t.Parallel()

	var document any
	require.NoError(t, json.Unmarshal([]byte(`{
		"name": "Site",
		"Description": "matches without regard to case",
		"nmae": "typo",
		"theme": {"anything": "goes"},
		"i18n": {"locales": ["en"], "strategi": "prefix"},
		"fonts": [{"type": "google", "url": "u", "weight": 400}]
	}`), &document))

	var unknown []string
	collectUnknownKeys(document, reflect.TypeFor[config.WebsiteConfig](), "", &unknown)

	assert.ElementsMatch(t, []string{"nmae", "i18n.strategi", "fonts[0].weight"}, unknown)
}

func TestResolveInputs(t *testing.T) {
	t.Parallel()
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
		t.Cleanup(func() { require.NoError(t, sandbox.Close()) })
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := Resolve(ctx, nil, sandbox)
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, sandbox.CallCounts["ReadFileLimit"])
	})
	t.Run("missing source", func(t *testing.T) {
		t.Parallel()
		_, err := Resolve(t.Context(), nil, nil)
		require.ErrorIs(t, err, ErrInvalid)
	})
	t.Run("nil option", func(t *testing.T) {
		t.Parallel()
		sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
		t.Cleanup(func() { require.NoError(t, sandbox.Close()) })
		_, err := Resolve(t.Context(), nil, sandbox, nil)
		require.ErrorIs(t, err, ErrInvalid)
	})
}

func TestUnknownKeysLimit(t *testing.T) {
	t.Parallel()
	website := reflect.TypeFor[config.WebsiteConfig]()
	keys := make(map[string]any, maxReportedKeys+4)
	for index := range maxReportedKeys + 4 {
		keys[strings.Repeat("x", index)] = true
	}
	var unknown []string
	collectUnknownKeys(keys, website, "", &unknown)
	require.Len(t, unknown, maxReportedKeys+1)
	unknown = nil
	collectUnknownKeys(map[string]any{strings.Repeat("é", maxKeyBytes): true}, website, "", &unknown)
	require.Equal(t, []string{"<key longer than 512 bytes>"}, unknown)
}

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

package generator_adapters

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/safedisk"
)

func TestNewDrivenI18nEmitter(t *testing.T) {
	t.Parallel()

	config := I18nEmitterConfig{}
	sourceSandbox := safedisk.NewMockSandbox("/source", safedisk.ModeReadOnly)
	defer sourceSandbox.Close()

	emitter := NewDrivenI18nEmitter(config, sourceSandbox)

	require.NotNil(t, emitter)

	var _ generator_domain.I18nEmitterPort = emitter
}

func TestDrivenI18nEmitter_EmitI18n(t *testing.T) {
	t.Parallel()

	t.Run("empty I18nSourceDir skips emission", func(t *testing.T) {
		t.Parallel()

		config := I18nEmitterConfig{}
		sourceSandbox := safedisk.NewMockSandbox("/source", safedisk.ModeReadOnly)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, err := emitter.EmitI18n(t.Context())

		require.NoError(t, err)
		assert.Nil(t, encoded)
	})

	t.Run("directory does not exist skips emission", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		config := I18nEmitterConfig{
			I18nSourceDir: "nonexistent",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.Nil(t, encoded)
	})

	t.Run("empty directory with no JSON files skips", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))

		config := I18nEmitterConfig{
			I18nSourceDir: "locales",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.Nil(t, encoded)
	})

	t.Run("directory with only non-JSON files skips", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))
		require.NoError(t, os.WriteFile(filepath.Join(localesDir, "readme.txt"), []byte("not json"), 0640))

		config := I18nEmitterConfig{
			I18nSourceDir: "locales",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.Nil(t, encoded)
	})

	t.Run("single locale file generates output", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))
		require.NoError(t, os.WriteFile(
			filepath.Join(localesDir, "en.json"),
			[]byte(`{"greeting": "Hello"}`),
			0640,
		))

		config := I18nEmitterConfig{
			I18nSourceDir: "locales",
			DefaultLocale: "en",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.NotEmpty(t, encoded, "the encoded binary is returned for staging, not written")
	})

	t.Run("BaseDir set resolves path with prefix", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "myproject", "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))
		require.NoError(t, os.WriteFile(
			filepath.Join(localesDir, "en.json"),
			[]byte(`{"hello": "world"}`),
			0640,
		))

		config := I18nEmitterConfig{
			BaseDir:       "myproject",
			I18nSourceDir: "locales",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.NotEmpty(t, encoded)
	})

	t.Run("BaseDir dot does not prefix path", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))
		require.NoError(t, os.WriteFile(
			filepath.Join(localesDir, "en.json"),
			[]byte(`{"test": "value"}`),
			0640,
		))

		config := I18nEmitterConfig{
			BaseDir:       ".",
			I18nSourceDir: "locales",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.NotEmpty(t, encoded)
	})

	t.Run("empty default locale falls back to en", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))
		require.NoError(t, os.WriteFile(
			filepath.Join(localesDir, "en.json"),
			[]byte(`{"key": "value"}`),
			0640,
		))

		config := I18nEmitterConfig{
			I18nSourceDir: "locales",
			DefaultLocale: "",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.NotEmpty(t, encoded)
	})

	t.Run("invalid JSON file is handled gracefully", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(localesDir, 0750))
		require.NoError(t, os.WriteFile(
			filepath.Join(localesDir, "en.json"),
			[]byte("not valid json{{{"),
			0640,
		))

		config := I18nEmitterConfig{
			I18nSourceDir: "locales",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.Nil(t, encoded)
	})

	t.Run("subdirectories in locales directory are skipped", func(t *testing.T) {
		t.Parallel()

		sourceDir := t.TempDir()

		localesDir := filepath.Join(sourceDir, "locales")
		require.NoError(t, os.MkdirAll(filepath.Join(localesDir, "subdir"), 0750))
		require.NoError(t, os.WriteFile(
			filepath.Join(localesDir, "en.json"),
			[]byte(`{"message": "hi"}`),
			0640,
		))

		config := I18nEmitterConfig{
			I18nSourceDir: "locales",
		}

		sourceSandbox, err := safedisk.NewSandbox(sourceDir, safedisk.ModeReadOnly)
		require.NoError(t, err)
		defer sourceSandbox.Close()

		emitter := NewDrivenI18nEmitter(config, sourceSandbox)
		encoded, emitErr := emitter.EmitI18n(t.Context())

		require.NoError(t, emitErr)
		assert.NotEmpty(t, encoded)
	})
}

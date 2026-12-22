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

package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/wal/wal_domain"
)

func TestNewProvider(t *testing.T) {
	t.Parallel()

	t.Run("returns non-nil provider", func(t *testing.T) {
		t.Parallel()

		provider := NewProvider(Config{})

		require.NotNil(t, provider)
	})

	t.Run("returns otter database type", func(t *testing.T) {
		t.Parallel()

		provider := NewProvider(Config{})
		assert.Equal(t, DatabaseTypeOtter, provider.GetDatabaseType())
	})
}

func TestBuildWALConfig(t *testing.T) {
	t.Parallel()

	t.Run("joins directory and subdirectory", func(t *testing.T) {
		t.Parallel()

		config := buildWALConfig("/base/wal", "registry", wal_domain.SyncModeBatched, 5000)

		assert.Equal(t, filepath.Join("/base/wal", "registry"), config.Dir)
	})

	t.Run("preserves sync mode", func(t *testing.T) {
		t.Parallel()

		config := buildWALConfig("/wal", "orchestrator", wal_domain.SyncModeEveryWrite, 1000)

		assert.Equal(t, wal_domain.SyncModeEveryWrite, config.SyncMode)
	})

	t.Run("preserves snapshot threshold", func(t *testing.T) {
		t.Parallel()

		config := buildWALConfig("/wal", "sub", wal_domain.SyncModeBatched, 7500)

		assert.Equal(t, 7500, config.SnapshotThreshold)
	})

	t.Run("applies defaults via WithDefaults", func(t *testing.T) {
		t.Parallel()

		config := buildWALConfig("/wal", "sub", wal_domain.SyncModeBatched, 100)

		assert.NotEmpty(t, config.Dir)
	})
}

func TestStringKeyCodec_EdgeCases(t *testing.T) {
	t.Parallel()

	codec := StringKeyCodec{}

	t.Run("handles unicode key", func(t *testing.T) {
		t.Parallel()

		unicodeKey := "artefact-\u00e9\u00e8\u00ea-\U0001F600"

		encoded, err := codec.EncodeKey(unicodeKey)
		require.NoError(t, err)

		decoded, err := codec.DecodeKey(encoded)
		require.NoError(t, err)

		assert.Equal(t, unicodeKey, decoded)
		assert.True(t, utf8.ValidString(decoded))
	})

	t.Run("handles large key", func(t *testing.T) {
		t.Parallel()

		largeKey := strings.Repeat("a", 10000)

		encoded, err := codec.EncodeKey(largeKey)
		require.NoError(t, err)

		decoded, err := codec.DecodeKey(encoded)
		require.NoError(t, err)

		assert.Equal(t, largeKey, decoded)
	})

	t.Run("handles key with null bytes", func(t *testing.T) {
		t.Parallel()

		keyWithNull := "before\x00after"

		encoded, err := codec.EncodeKey(keyWithNull)
		require.NoError(t, err)

		decoded, err := codec.DecodeKey(encoded)
		require.NoError(t, err)

		assert.Equal(t, keyWithNull, decoded)
	})
}

func TestArtefactMetaCodec_EdgeCases(t *testing.T) {
	t.Parallel()

	codec := ArtefactMetaCodec{}

	t.Run("handles unicode fields", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ID:         "id-\u00fc\u00f6\u00e4",
			SourcePath: "/images/caf\u00e9/photo.jpg",
			Status:     registry_dto.VariantStatusReady,
		}

		encoded, err := codec.EncodeValue(artefact)
		require.NoError(t, err)

		decoded, err := codec.DecodeValue(encoded)
		require.NoError(t, err)

		assert.Equal(t, artefact.ID, decoded.ID)
		assert.Equal(t, artefact.SourcePath, decoded.SourcePath)
	})

	t.Run("handles artefact with many variants", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{
			ID:             "big-art",
			SourcePath:     "/images/big.jpg",
			Status:         registry_dto.VariantStatusReady,
			ActualVariants: make([]registry_dto.Variant, 100),
		}
		for index := range artefact.ActualVariants {
			artefact.ActualVariants[index] = registry_dto.Variant{
				VariantID:  "v-" + strings.Repeat("x", 50),
				StorageKey: "sk-" + strings.Repeat("y", 50),
				MimeType:   "image/webp",
			}
		}

		encoded, err := codec.EncodeValue(artefact)
		require.NoError(t, err)

		decoded, err := codec.DecodeValue(encoded)
		require.NoError(t, err)

		assert.Len(t, decoded.ActualVariants, 100)
	})

	t.Run("handles empty artefact", func(t *testing.T) {
		t.Parallel()

		artefact := &registry_dto.ArtefactMeta{}

		encoded, err := codec.EncodeValue(artefact)
		require.NoError(t, err)

		decoded, err := codec.DecodeValue(encoded)
		require.NoError(t, err)

		assert.Equal(t, "", decoded.ID)
	})

	t.Run("returns error for truncated JSON", func(t *testing.T) {
		t.Parallel()

		_, err := codec.DecodeValue([]byte(`{"ID": "test`))

		assert.Error(t, err)
	})

	t.Run("returns error for empty bytes", func(t *testing.T) {
		t.Parallel()

		_, err := codec.DecodeValue([]byte{})

		assert.Error(t, err)
	})
}

func TestTaskCodec_EdgeCases(t *testing.T) {
	t.Parallel()

	codec := TaskCodec{}

	t.Run("handles task with complex payload", func(t *testing.T) {
		t.Parallel()

		now := time.Now().Truncate(time.Millisecond)
		task := &orchestrator_domain.Task{
			ID:         "complex-task",
			WorkflowID: "wf-1",
			Executor:   "image.process",
			Status:     orchestrator_domain.StatusPending,
			CreatedAt:  now,
			UpdatedAt:  now,
			ExecuteAt:  now,
			Payload: map[string]any{
				"nested": map[string]any{
					"key": "value",
				},
				"list":    []any{1.0, 2.0, 3.0},
				"unicode": "\u00e9\u00e8\u00ea",
			},
		}

		encoded, err := codec.EncodeValue(task)
		require.NoError(t, err)

		decoded, err := codec.DecodeValue(encoded)
		require.NoError(t, err)

		assert.Equal(t, task.ID, decoded.ID)
		assert.NotNil(t, decoded.Payload)
	})

	t.Run("handles empty task", func(t *testing.T) {
		t.Parallel()

		task := &orchestrator_domain.Task{}

		encoded, err := codec.EncodeValue(task)
		require.NoError(t, err)

		decoded, err := codec.DecodeValue(encoded)
		require.NoError(t, err)

		assert.Equal(t, "", decoded.ID)
	})

	t.Run("returns error for truncated JSON", func(t *testing.T) {
		t.Parallel()

		_, err := codec.DecodeValue([]byte(`{"ID": "test`))

		assert.Error(t, err)
	})

	t.Run("returns error for empty bytes", func(t *testing.T) {
		t.Parallel()

		_, err := codec.DecodeValue([]byte{})

		assert.Error(t, err)
	})
}

func TestClosedProviderDoesNotPublishFactories(t *testing.T) {
	t.Parallel()
	provider := NewProvider(Config{})
	require.NoError(t, provider.Connect(t.Context()))
	first, err := provider.RegistryDALFactory()
	require.NoError(t, err)
	require.NoError(t, provider.Close(t.Context()))
	require.NoError(t, provider.Close(t.Context()))
	registry, err := provider.RegistryDALFactory()
	require.Error(t, err)
	require.Nil(t, registry)
	orchestrator, err := provider.OrchestratorDALFactory()
	require.Error(t, err)
	require.Nil(t, orchestrator)
	require.NoError(t, provider.Connect(t.Context()))
	t.Cleanup(func() { require.NoError(t, provider.Close(t.Context())) })
	second, err := provider.RegistryDALFactory()
	require.NoError(t, err)
	require.NotSame(t, first, second)
}

type checkpointGate struct {
	entered  chan struct{}
	resume   chan struct{}
	closeErr error
	closed   int
}

func (g *checkpointGate) Close(ctx context.Context) error {
	g.closed++
	return errors.Join(g.closeErr, context.Cause(ctx))
}

func (g *checkpointGate) Checkpoint(ctx context.Context) error {
	close(g.entered)
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-g.resume:
		return nil
	}
}

func TestProviderCheckpointAndClose(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeoutCause(t.Context(), 5*time.Second, errors.New("checkpoint stalled"))
	defer cancel()
	provider := NewProvider(Config{})
	require.NoError(t, provider.Connect(ctx))
	gate := &checkpointGate{entered: make(chan struct{}), resume: make(chan struct{}), closeErr: errors.New("cache close failed")}
	provider.persistentCaches = append(provider.persistentCaches, gate)
	finished := make(chan error, 1)
	go func() { finished <- provider.Checkpoint(ctx) }()
	select {
	case <-ctx.Done():
		t.Fatal(context.Cause(ctx))
	case <-gate.entered:
	}
	require.NoError(t, provider.HealthCheck(ctx))
	cancelled, stop := context.WithCancelCause(ctx)
	cause := errors.New("wait abandoned")
	stop(cause)
	require.ErrorIs(t, provider.Close(cancelled), cause)
	require.Zero(t, gate.closed)
	close(gate.resume)
	require.NoError(t, <-finished)
	require.ErrorIs(t, provider.Checkpoint(cancelled), cause)
	require.ErrorIs(t, provider.WriteRegistrySnapshot(cancelled, t.TempDir()), cause)
	require.ErrorIs(t, provider.Close(cancelled), gate.closeErr)
	require.ErrorIs(t, provider.HealthCheck(ctx), errProviderNotConnected)
	require.NoError(t, provider.Close(ctx))
	require.Equal(t, 1, gate.closed)
	require.ErrorIs(t, provider.Connect(cancelled), cause)
	require.ErrorIs(t, provider.HealthCheck(ctx), errProviderNotConnected)
}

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

package goscriptc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/piko-sh/goscript/generation"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/gsclient"
)

func TestNew_RejectsMissingStoreOrInvalidCache(t *testing.T) {
	_, err := New(Options{})
	require.ErrorContains(t, err, "product store")
	store, err := gsclient.OpenStore(t.TempDir())
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "regular-file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	_, err = New(Options{Store: store, CacheDirectory: file})
	require.ErrorContains(t, err, "creating the goscript cache")
}

func TestCompile_WaitingBuildHonoursDeadline(t *testing.T) {
	store, err := gsclient.OpenStore(t.TempDir())
	require.NoError(t, err)
	backend, err := New(Options{Store: store})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, backend.Close()) })
	require.Same(t, store, backend.Store())
	backend.build <- struct{}{}
	defer func() { <-backend.build }()
	expired := errors.New("waiting for compiler expired")
	ctx, cancel := context.WithTimeoutCause(t.Context(), 10*time.Millisecond, expired)
	defer cancel()
	_, err = backend.Compile(ctx, &clientscript.Request{Kind: clientscript.KindComponent, SourcePath: "counter.pkc"})
	require.ErrorIs(t, err, expired)
	require.Empty(t, store.Entries())
}

func TestWriteNativeModule_ConfinesGeneration(t *testing.T) {
	directory, outside := t.TempDir(), t.TempDir()
	_, err := writeNativeModule(t.Context(), directory, "../escape", nil)
	require.ErrorIs(t, err, gsclient.ErrInvalidFile)
	require.NoError(t, os.Symlink(outside, filepath.Join(directory, nativeDirectory)))
	_, err = writeNativeModule(t.Context(), directory, gsclient.Digest([]byte("generation")), nil)
	require.Error(t, err)
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestRecordSealedComponent_RejectsIncompleteProducts(t *testing.T) {
	for _, test := range []struct {
		name     string
		products []generation.Product
	}{
		{"no product", nil},
		{"many products", []generation.Product{{}, {}}},
		{"no module", []generation.Product{{Modules: []string{"module.mjs"}}}},
		{"many modules", []generation.Product{{Modules: []string{"first.wasm", "second.wasm"}}}},
		{"missing ABI", []generation.Product{{Modules: []string{"module.wasm"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			product := generation.Manifest{Products: test.products}
			_, err := recordSealedComponent(t.Context(), &product, map[string][]byte{"module.wasm": {0}})
			require.ErrorIs(t, err, errNativeProduct)
		})
	}
}

func TestRecordSealedComponent_PropagatesCancellation(t *testing.T) {
	cause := errors.New("build superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	product := generation.Manifest{Products: []generation.Product{{Modules: []string{"module.wasm"}}}}
	_, err := recordSealedComponent(ctx, &product, nil)
	require.ErrorIs(t, err, cause)
}

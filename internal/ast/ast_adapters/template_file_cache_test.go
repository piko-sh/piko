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

package ast_adapters

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

type failingRemoveSandbox struct {
	*safedisk.MockSandbox
	failPath string
}

func (s *failingRemoveSandbox) Remove(path string) error {
	if path == s.failPath {
		return errors.New("disk is read-only")
	}
	return s.MockSandbox.Remove(path)
}

func TestTemplateFileCache_GetTreatsCorruptFilesAsMissesAndDeletesThem(t *testing.T) {
	testCases := []struct {
		mutate func([]byte) []byte
		name   string
	}{
		{name: "empty file", mutate: func([]byte) []byte { return nil }},
		{name: "shorter than a frame header", mutate: func(data []byte) []byte { return data[:7] }},
		{name: "truncated to half", mutate: func(data []byte) []byte { return data[:len(data)/2] }},
		{name: "flipped byte", mutate: func(data []byte) []byte {
			data[len(data)/2] ^= 0x5a
			return data
		}},
		{name: "every byte inverted", mutate: func(data []byte) []byte {
			for index := range data {
				data[index] = ^data[index]
			}
			return data
		}},
		{name: "random bytes", mutate: func(data []byte) []byte {
			return []byte("this is not an encoded AST at all, just some text")
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := t.Context()
			sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
			cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox})
			require.NoError(t, err)
			t.Cleanup(func() { cache.Shutdown(context.Background()) })
			cache.Start(ctx)

			tree, err := ast_domain.Parse(ctx, corruptionTestTemplate, "corrupt.pk", nil)
			require.NoError(t, err)
			require.NoError(t, cache.Set(ctx, "corrupt-key", tree))

			filePath := cache.getFilePath("corrupt-key")
			stored, err := sandbox.ReadFile(filePath)
			require.NoError(t, err)
			require.NoError(t, sandbox.WriteFile(filePath, testCase.mutate(append([]byte(nil), stored...)), cacheFilePermissions))

			ast, err := cache.Get(ctx, "corrupt-key")
			require.ErrorIs(t, err, ast_domain.ErrCacheMiss)
			assert.Nil(t, ast)

			assert.Eventually(t, func() bool {
				_, readErr := sandbox.ReadFile(filePath)
				return errors.Is(readErr, fs.ErrNotExist)
			}, 5*time.Second, 5*time.Millisecond)
		})
	}
}

func TestTemplateFileCache_ExpiryIsStoredInTheFrame(t *testing.T) {
	for _, compressed := range []bool{true, false} {
		t.Run(map[bool]string{true: "compressed", false: "plain"}[compressed], func(t *testing.T) {
			ctx := t.Context()
			sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
			mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
			cache, err := newTemplateFileCache(templateFileCacheConfig{
				BaseDir:            "/cache",
				Sandbox:            sandbox,
				Clock:              mockClock,
				DisableCompression: !compressed,
			})
			require.NoError(t, err)
			t.Cleanup(func() { cache.Shutdown(context.Background()) })

			tree, err := ast_domain.Parse(ctx, corruptionTestTemplate, "expiry.pk", nil)
			require.NoError(t, err)
			require.NoError(t, cache.SetWithTTL(ctx, "fresh", tree, time.Hour))

			stored, err := sandbox.ReadFile(cache.getFilePath("fresh"))
			require.NoError(t, err)
			assert.Equal(t, !compressed, bytes.HasPrefix(stored, []byte("PWK1")), "the stored form follows the compression setting")
			frame, err := cache.compressor.Decode(stored)
			require.NoError(t, err)
			view, err := openTemplateFrame(frame)
			require.NoError(t, err)
			expiry := mockClock.Now().Add(time.Hour).UnixNano()
			assert.Equal(t, expiry, view.ExpiresAtUnixNano())

			loaded, err := cache.Get(ctx, "fresh")
			require.NoError(t, err)
			require.NotNil(t, loaded.ExpiresAtUnixNano)
			assert.Equal(t, expiry, *loaded.ExpiresAtUnixNano)
			assert.Nil(t, tree.ExpiresAtUnixNano, "storing never changes the caller's tree")

			mockClock.Advance(2 * time.Hour)
			_, err = cache.Get(ctx, "fresh")
			require.ErrorIs(t, err, ast_domain.ErrCacheMiss, "an entry past its expiry is a miss")
			require.Len(t, cache.deleteChan, 1)
			assert.Equal(t, "fresh", <-cache.deleteChan)

			require.NoError(t, cache.Set(ctx, "forever", tree))
			loaded, err = cache.Get(ctx, "forever")
			require.NoError(t, err)
			assert.Nil(t, loaded.ExpiresAtUnixNano)
		})
	}
}

func TestTemplateFileCache_StoredFormatMustMatchTheSetting(t *testing.T) {
	for _, compressed := range []bool{true, false} {
		t.Run(map[bool]string{true: "plain frame while compressing", false: "compressed stream while plain"}[compressed], func(t *testing.T) {
			ctx := t.Context()
			sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
			writer, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, DisableCompression: compressed})
			require.NoError(t, err)
			t.Cleanup(func() { writer.Shutdown(context.Background()) })
			reader, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, DisableCompression: !compressed})
			require.NoError(t, err)
			t.Cleanup(func() { reader.Shutdown(context.Background()) })

			tree, err := ast_domain.Parse(ctx, corruptionTestTemplate, "format.pk", nil)
			require.NoError(t, err)
			require.NoError(t, writer.Set(ctx, "format", tree))

			_, err = reader.Get(ctx, "format")
			require.ErrorIs(t, err, ast_domain.ErrCacheMiss)
			require.Len(t, reader.deleteChan, 1)
			assert.Equal(t, "format", <-reader.deleteChan)
		})
	}
}

func TestTemplateFileCache_GetAfterShutdownKeepsTheFile(t *testing.T) {
	ctx := t.Context()
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox})
	require.NoError(t, err)

	tree, err := ast_domain.Parse(ctx, corruptionTestTemplate, "closed.pk", nil)
	require.NoError(t, err)
	require.NoError(t, cache.Set(ctx, "closed", tree))
	cache.Shutdown(context.Background())

	_, err = cache.Get(ctx, "closed")
	require.ErrorIs(t, err, framecompress.ErrClosed)
	assert.Empty(t, cache.deleteChan, "a closed compressor is not a corrupt file")
}

func TestTemplateFileCache_FrameLimitsBoundWrites(t *testing.T) {
	t.Cleanup(resetFrameLimits)
	templateASTDefault.Set(astLimits(FrameLimits{}, wire.WithMaxDepth(1)))
	ctx := t.Context()
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache, err := newTemplateFileCache(templateFileCacheConfig{
		BaseDir: "/cache",
		Sandbox: sandbox,
	})
	require.NoError(t, err)
	t.Cleanup(func() { cache.Shutdown(context.Background()) })

	tree, err := ast_domain.Parse(ctx, "<div><span><b>deep</b></span></div>", "deep.pk", nil)
	require.NoError(t, err)
	err = cache.Set(ctx, "deep", tree)
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "a frame its readers would reject is never written")
	_, err = sandbox.Stat(cache.getFilePath("deep"))
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestTemplateFileCache_StartAndShutdownAreIdempotent(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, NumDeletionWorkers: 2})
	require.NoError(t, err)

	cache.Start(t.Context())
	cache.Start(t.Context())
	cache.Shutdown(context.Background())
	cache.Shutdown(context.Background())

	assert.NotPanics(t, func() { cache.enqueueDeletion(context.Background(), "after-shutdown") })
	assert.Zero(t, sandbox.CallCounts["Close"], "an injected sandbox is closed by its owner")
}

func TestTemplateFileCache_EnqueueDeletionDropsWhenQueueIsFull(t *testing.T) {
	cache, err := newTemplateFileCache(templateFileCacheConfig{
		BaseDir:           "/cache",
		Sandbox:           safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite),
		DeletionQueueSize: 1,
	})
	require.NoError(t, err)
	t.Cleanup(func() { cache.Shutdown(context.Background()) })

	cache.enqueueDeletion(context.Background(), "first")
	cache.enqueueDeletion(context.Background(), "second")

	require.Len(t, cache.deleteChan, 1)
	assert.Equal(t, "first", <-cache.deleteChan)
}

func TestTemplateFileCache_ShutdownWithoutStart(t *testing.T) {
	cache, err := newTemplateFileCache(templateFileCacheConfig{
		BaseDir: "/cache",
		Sandbox: safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite),
	})
	require.NoError(t, err)

	assert.NotPanics(t, func() { cache.Shutdown(context.Background()) })
}

func TestTemplateFileCache_WorkersStopWhenContextIsCancelled(t *testing.T) {
	cache, err := newTemplateFileCache(templateFileCacheConfig{
		BaseDir: "/cache",
		Sandbox: safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite),
	})
	require.NoError(t, err)
	t.Cleanup(func() { cache.Shutdown(context.Background()) })

	ctx, cancel := context.WithCancelCause(context.Background())
	cache.Start(ctx)
	cancel(errors.New("test finished with the workers"))

	stopped := make(chan struct{})
	go func() {
		cache.wg.Wait()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "deletion workers did not stop after their context was cancelled")
	}
}

func TestTemplateFileCache_OwnedSandboxIsClosedOnShutdown(t *testing.T) {
	directory := t.TempDir()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:          directory,
		AllowedPaths: []string{directory},
		Enabled:      true,
	})
	require.NoError(t, err)

	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: directory, SandboxFactory: factory})
	require.NoError(t, err)
	require.True(t, cache.ownsSandbox)

	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{TagName: "div"}}}
	require.NoError(t, cache.Set(context.Background(), "owned-key", tree))

	cache.Shutdown(context.Background())

	_, err = cache.sandbox.ReadFile(cache.getFilePath("owned-key"))
	assert.Error(t, err, "reads through a closed sandbox fail")
}

func TestResolveCacheSandbox(t *testing.T) {
	directory := t.TempDir()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:          directory,
		AllowedPaths: []string{directory},
		Enabled:      true,
	})
	require.NoError(t, err)

	injected := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)

	testCases := []struct {
		name      string
		config    templateFileCacheConfig
		wantOwned bool
		wantError bool
	}{
		{name: "injected sandbox is borrowed", config: templateFileCacheConfig{BaseDir: directory, Sandbox: injected}},
		{name: "factory sandbox is owned", config: templateFileCacheConfig{BaseDir: directory, SandboxFactory: factory}, wantOwned: true},
		{name: "default sandbox is owned", config: templateFileCacheConfig{BaseDir: directory}, wantOwned: true},
		{name: "factory rejects a path outside its allowed paths", config: templateFileCacheConfig{BaseDir: t.TempDir(), SandboxFactory: factory}, wantError: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sandbox, owned, err := resolveCacheSandbox(testCase.config)
			if testCase.wantError {
				require.Error(t, err)
				assert.Nil(t, sandbox)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, sandbox)
			assert.Equal(t, testCase.wantOwned, owned)
			if owned {
				assert.NoError(t, sandbox.Close())
			}
		})
	}
}

func TestTemplateFileCache_StartPrunesStaleCacheFiles(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	require.NoError(t, sandbox.MkdirAll("ab", cacheDirectoryPermissions))
	require.NoError(t, sandbox.WriteFile(atomicTempPath("0123"), []byte("half"), cacheFilePermissions))
	require.NoError(t, sandbox.WriteFile("ab/ast_old.tmp", []byte("other"), cacheFilePermissions))
	require.NoError(t, sandbox.WriteFile("ab/0123"+cacheFileSuffix, []byte("current"), cacheFilePermissions))
	require.NoError(t, sandbox.WriteFile("unrelated.txt", []byte("other"), cacheFilePermissions))

	cache, err := newTemplateFileCache(templateFileCacheConfig{
		BaseDir:            "/cache",
		Sandbox:            sandbox,
		Clock:              staleTempClock(),
		NumDeletionWorkers: 1,
	})
	require.NoError(t, err)
	cache.Start(t.Context())
	require.Eventually(t, func() bool {
		_, statErr := sandbox.Stat(atomicTempPath("0123"))
		return errors.Is(statErr, fs.ErrNotExist)
	}, 5*time.Second, time.Millisecond, "an old temporary file of an atomic write is removed at start")
	cache.Shutdown(context.Background())

	_, err = sandbox.Stat("ab/ast_old.tmp")
	require.NoError(t, err, "files the cache does not write are kept")
	_, err = sandbox.Stat("ab/0123" + cacheFileSuffix)
	require.NoError(t, err, "a current cache file is kept")
	_, err = sandbox.Stat("unrelated.txt")
	require.NoError(t, err, "a file with another suffix is kept")
}

func TestTemplateFileCache_PruneKeepsRecentAtomicTempFiles(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	require.NoError(t, sandbox.MkdirAll("ab", cacheDirectoryPermissions))
	recent := atomicTempPath("0123")
	require.NoError(t, sandbox.WriteFile(recent, []byte("in flight"), cacheFilePermissions))

	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, Clock: clock.NewMockClock(time.Now())})
	require.NoError(t, err)
	removed, removeErr, walkErr := cache.removeStaleCacheFiles(t.Context())
	assert.Zero(t, removed)
	require.NoError(t, removeErr)
	require.NoError(t, walkErr)
	_, err = sandbox.Stat(recent)
	require.NoError(t, err, "a write that may still be running keeps its temporary file")
}

func TestTemplateFileCache_PruneContinuesPastUnremovableFiles(t *testing.T) {
	mock := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	require.NoError(t, mock.MkdirAll("ab", cacheDirectoryPermissions))
	require.NoError(t, mock.WriteFile(atomicTempPath("0000"), []byte("half"), cacheFilePermissions))
	require.NoError(t, mock.WriteFile(atomicTempPath("ffff"), []byte("half"), cacheFilePermissions))
	sandbox := &failingRemoveSandbox{MockSandbox: mock, failPath: atomicTempPath("0000")}

	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, Clock: staleTempClock(), NumDeletionWorkers: 1})
	require.NoError(t, err)
	removed, removeErr, walkErr := cache.removeStaleCacheFiles(t.Context())
	assert.Equal(t, 1, removed)
	require.ErrorContains(t, removeErr, "disk is read-only")
	require.NoError(t, walkErr)

	_, err = mock.Stat(atomicTempPath("ffff"))
	require.ErrorIs(t, err, fs.ErrNotExist, "a file after an unremovable one is still removed")
	assert.NotPanics(t, func() { cache.pruneStaleCacheFiles(t.Context()) })
}

func TestTemplateFileCache_PruneLimitIgnoresCurrentCacheFiles(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	require.NoError(t, sandbox.MkdirAll("ab", cacheDirectoryPermissions))
	for _, name := range []string{"0001", "0002", "0003", "0004"} {
		require.NoError(t, sandbox.WriteFile("ab/"+name+cacheFileSuffix, []byte("current"), cacheFilePermissions))
	}
	require.NoError(t, sandbox.WriteFile(atomicTempPath("0001"), []byte("half"), cacheFilePermissions))

	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, Clock: staleTempClock(), MaxPruneEntries: 1})
	require.NoError(t, err)
	removed, _, walkErr := cache.removeStaleCacheFiles(t.Context())
	require.NoError(t, walkErr, "current cache files never use up the limit")
	assert.Equal(t, 1, removed)

	require.NoError(t, sandbox.WriteFile(atomicTempPath("0002"), []byte("half"), cacheFilePermissions))
	require.NoError(t, sandbox.WriteFile(atomicTempPath("0003"), []byte("half"), cacheFilePermissions))
	_, _, walkErr = cache.removeStaleCacheFiles(t.Context())
	require.ErrorIs(t, walkErr, errPruneEntryLimitExceeded)
	assert.NotPanics(t, func() { cache.pruneStaleCacheFiles(t.Context()) })
}

func TestTemplateFileCache_SetRejectsNilAST(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox})
	require.NoError(t, err)
	t.Cleanup(func() { cache.Shutdown(context.Background()) })

	err = cache.Set(t.Context(), "nil-key", nil)
	require.ErrorIs(t, err, errNilAST)

	err = cache.SetWithTTL(t.Context(), "nil-ttl-key", nil, time.Minute)
	require.ErrorIs(t, err, errNilAST)
}

func TestTemplateFileCache_GetEvictsOversizedFiles(t *testing.T) {
	ctx := t.Context()
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox})
	require.NoError(t, err)
	cache.maxFileBytes = 16
	t.Cleanup(func() { cache.Shutdown(context.Background()) })

	filePath := cache.getFilePath("oversized")
	require.NoError(t, sandbox.WriteFile(filePath, make([]byte, 32), cacheFilePermissions))

	ast, err := cache.Get(ctx, "oversized")
	require.ErrorIs(t, err, ast_domain.ErrCacheMiss)
	assert.Nil(t, ast)
	require.Len(t, cache.deleteChan, 1)
	assert.Equal(t, "oversized", <-cache.deleteChan)
}

func TestTemplateFileCache_GetEvictsSchemaMismatchAsMiss(t *testing.T) {
	ctx := t.Context()
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, DisableCompression: true})
	require.NoError(t, err)
	t.Cleanup(func() { cache.Shutdown(context.Background()) })

	tree, err := ast_domain.Parse(ctx, corruptionTestTemplate, "schema.pk", nil)
	require.NoError(t, err)
	root, err := (&templateValueBuilder{}).buildTemplateValue(tree, nil, nil)
	require.NoError(t, err)
	otherSchema, err := template_ast_pwk.EncodeTemplateAST(nil, root, wire.WithChecksum(true), wire.WithFingerprintSalt([]byte("other")))
	require.NoError(t, err)

	require.NoError(t, sandbox.WriteFile(cache.getFilePath("other-schema"), otherSchema, cacheFilePermissions))

	ast, err := cache.Get(ctx, "other-schema")
	require.ErrorIs(t, err, ast_domain.ErrCacheMiss)
	assert.Nil(t, ast)
	require.Len(t, cache.deleteChan, 1)
	assert.Equal(t, "other-schema", <-cache.deleteChan)
}

func TestTemplateFileCache_PruneReportsWalkFailure(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	sandbox.WalkDirErr = errors.New("directory cannot be read")

	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, NumDeletionWorkers: 1})
	require.NoError(t, err)
	_, _, walkErr := cache.removeStaleCacheFiles(t.Context())
	require.ErrorContains(t, walkErr, "directory cannot be read")
	assert.NotPanics(t, func() { cache.pruneStaleCacheFiles(t.Context()) })
}

func TestTemplateFileCache_PruneHonoursCancellationAndShutdown(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	require.NoError(t, sandbox.MkdirAll("ab", cacheDirectoryPermissions))
	require.NoError(t, sandbox.WriteFile(atomicTempPath("0123"), []byte("half"), cacheFilePermissions))
	cause := errors.New("shutting down")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: "/cache", Sandbox: sandbox, Clock: staleTempClock(), NumDeletionWorkers: 1})
	require.NoError(t, err)
	removed, removeErr, walkErr := cache.removeStaleCacheFiles(ctx)
	assert.Zero(t, removed)
	require.NoError(t, removeErr)
	require.ErrorIs(t, walkErr, cause)
	cache.pruneStaleCacheFiles(ctx)

	cache.Shutdown(context.Background())
	_, _, walkErr = cache.removeStaleCacheFiles(t.Context())
	require.ErrorIs(t, walkErr, errCacheShutdown)

	_, err = sandbox.Stat(atomicTempPath("0123"))
	require.NoError(t, err, "a stopped walk removes nothing")
}

func atomicTempPath(name string) string {
	return "ab/" + atomicTempFilePrefix + name + cacheFileSuffix + atomicTempFileInfix + "1"
}

func staleTempClock() clock.Clock {
	return clock.NewMockClock(time.Now().Add(2 * staleTempFileAge))
}

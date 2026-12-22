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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/wal/wal_adapters/driven_disk"
	"piko.sh/piko/internal/wal/wal_domain"
)

const (
	// snapshotFixtureEnv names an orchestrator snapshot file the benchmarks read instead of
	// synthetic tasks. The file is copied before use and never written.
	snapshotFixtureEnv = "PIKO_ORCHESTRATOR_SNAPSHOT"

	// syntheticTaskCount is the number of synthetic tasks the benchmarks use without a
	// fixture, matching the orchestrator store's default capacity.
	syntheticTaskCount = 100_000
)

// BenchmarkOrchestratorSnapshot measures loading and saving a full orchestrator task
// snapshot, either synthetic or the file named by PIKO_ORCHESTRATOR_SNAPSHOT.
//
// The load cases run after the decoded tasks are released, so the collector does not
// keep re-marking them and each case counts only its own work.
func BenchmarkOrchestratorSnapshot(b *testing.B) {
	ctx := b.Context()
	entries := benchSnapshotEntries(b)
	count := len(entries)
	legacyDir := writeBenchSnapshot(b, entries, driven_disk.NewBinaryCodec[string, *orchestrator_domain.Task](StringKeyCodec{}, p15TaskCodec{}))
	currentDir := writeBenchSnapshot(b, entries, newTaskBinaryCodec())

	b.Run(fmt.Sprintf("op=save/tasks=%d", count), func(b *testing.B) {
		snapshot := openBenchSnapshot(b, b.TempDir())
		b.ReportAllocs()
		for b.Loop() {
			if err := snapshot.Save(ctx, entries); err != nil {
				b.Fatal(err)
			}
		}
	})
	entries = nil
	runtime.GC()

	b.Run(fmt.Sprintf("op=load-legacy/tasks=%d", count), func(b *testing.B) {
		snapshot := openBenchSnapshot(b, legacyDir)
		b.ReportAllocs()
		for b.Loop() {
			drainBenchSnapshot(b, ctx, snapshot, count)
		}
	})
	b.Run(fmt.Sprintf("op=load/tasks=%d", count), func(b *testing.B) {
		snapshot := openBenchSnapshot(b, currentDir)
		b.ReportAllocs()
		for b.Loop() {
			drainBenchSnapshot(b, ctx, snapshot, count)
		}
	})
}

// BenchmarkOrchestratorStartup measures connecting the persistence provider over a full
// orchestrator snapshot: loading it, filling the cache and rebuilding the task indexes.
func BenchmarkOrchestratorStartup(b *testing.B) {
	ctx := b.Context()
	entries := benchSnapshotEntries(b)
	count := len(entries)
	walDir := b.TempDir()
	snapshotDir := writeBenchSnapshot(b, entries, newTaskBinaryCodec())
	entries = nil
	runtime.GC()
	require.NoError(b, os.MkdirAll(filepath.Join(walDir, "orchestrator"), 0o750))
	snapshotName := wal_domain.Config{}.WithDefaults().SnapshotFileName
	copyBenchFile(b, filepath.Join(snapshotDir, snapshotName), filepath.Join(walDir, "orchestrator", snapshotName))
	config := Config{
		OrchestratorCapacity: int64(count) + 1,
		Persistence: &PersistenceProviderConfig{
			Enabled:           true,
			WALDir:            walDir,
			SyncMode:          wal_domain.SyncModeBatched,
			SnapshotThreshold: 0,
		},
	}

	b.Run(fmt.Sprintf("tasks=%d", count), func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			provider := NewProvider(config)
			if err := provider.Connect(ctx); err != nil {
				b.Fatal(err)
			}
			if err := provider.Close(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// newTaskBinaryCodec returns the codec the orchestrator cache persists tasks with.
//
// Returns *driven_disk.BinaryCodec[string, *orchestrator_domain.Task] which is the codec.
func newTaskBinaryCodec() *driven_disk.BinaryCodec[string, *orchestrator_domain.Task] {
	return driven_disk.NewBinaryCodec[string, *orchestrator_domain.Task](StringKeyCodec{}, TaskCodec{})
}

// openBenchSnapshot opens the snapshot store in directory with the current task codec.
//
// Takes directory (string) which holds the snapshot.
//
// Returns *driven_disk.DiskSnapshot[string, *orchestrator_domain.Task] which is the
// store, closed when the benchmark ends.
func openBenchSnapshot(b *testing.B, directory string) *driven_disk.DiskSnapshot[string, *orchestrator_domain.Task] {
	b.Helper()
	config := wal_domain.Config{Dir: directory}.WithDefaults()
	snapshot, err := driven_disk.NewDiskSnapshot(b.Context(), config, newTaskBinaryCodec())
	require.NoError(b, err)
	b.Cleanup(func() { _ = snapshot.Close() })
	return snapshot
}

// drainBenchSnapshot reads every entry of a snapshot.
//
// Takes snapshot (*driven_disk.DiskSnapshot[string, *orchestrator_domain.Task]) which
// is read.
// Takes want (int) which is the number of entries the snapshot must hold.
func drainBenchSnapshot(b *testing.B, ctx context.Context, snapshot *driven_disk.DiskSnapshot[string, *orchestrator_domain.Task], want int) {
	count := 0
	for _, err := range snapshot.Load(ctx) {
		if err != nil {
			b.Fatal(err)
		}
		count++
	}
	if count != want {
		b.Fatalf("loaded %d entries, want %d", count, want)
	}
}

// writeBenchSnapshot saves entries with codec in a fresh directory.
//
// Takes entries ([]wal_domain.Entry[string, *orchestrator_domain.Task]) which are saved.
// Takes codec (*driven_disk.BinaryCodec[string, *orchestrator_domain.Task]) which
// encodes them.
//
// Returns string which is the directory holding the snapshot.
func writeBenchSnapshot(
	b *testing.B,
	entries []wal_domain.Entry[string, *orchestrator_domain.Task],
	codec *driven_disk.BinaryCodec[string, *orchestrator_domain.Task],
) string {
	b.Helper()
	directory := b.TempDir()
	config := wal_domain.Config{Dir: directory}.WithDefaults()
	snapshot, err := driven_disk.NewDiskSnapshot(b.Context(), config, codec)
	require.NoError(b, err)
	defer func() { _ = snapshot.Close() }()
	require.NoError(b, snapshot.Save(b.Context(), entries))
	return directory
}

// benchSnapshotEntries returns the tasks the benchmarks persist: those in the fixture
// named by PIKO_ORCHESTRATOR_SNAPSHOT, or synthetic tasks shaped like a blob GC chain.
//
// Returns []wal_domain.Entry[string, *orchestrator_domain.Task] which holds one set
// entry per task.
func benchSnapshotEntries(b *testing.B) []wal_domain.Entry[string, *orchestrator_domain.Task] {
	b.Helper()
	fixture := os.Getenv(snapshotFixtureEnv)
	if fixture == "" {
		return syntheticSnapshotEntries(syntheticTaskCount)
	}
	directory := b.TempDir()
	copyBenchFile(b, fixture, filepath.Join(directory, wal_domain.Config{}.WithDefaults().SnapshotFileName))
	snapshot := openBenchSnapshot(b, directory)
	var entries []wal_domain.Entry[string, *orchestrator_domain.Task]
	for entry, err := range snapshot.Load(b.Context()) {
		require.NoError(b, err)
		entries = append(entries, entry)
	}
	return entries
}

// syntheticSnapshotEntries builds tasks shaped like a recurring blob GC chain: half
// completed with a result, the rest still processing.
//
// Takes count (int) which is the number of tasks.
//
// Returns []wal_domain.Entry[string, *orchestrator_domain.Task] which holds one set
// entry per task.
func syntheticSnapshotEntries(count int) []wal_domain.Entry[string, *orchestrator_domain.Task] {
	base := time.Date(2026, 11, 4, 6, 0, 0, 0, time.UTC)
	entries := make([]wal_domain.Entry[string, *orchestrator_domain.Task], count)
	for i := range entries {
		id := fmt.Sprintf("84d25b98-5b32-430d-baac-%012d", i)
		created := base.Add(time.Duration(i) * 37 * time.Millisecond)
		task := &orchestrator_domain.Task{
			ID:               id,
			WorkflowID:       id,
			Executor:         "blob.gc",
			Status:           orchestrator_domain.StatusProcessing,
			DeduplicationKey: "blob.gc.hints",
			Attempt:          1,
			CreatedAt:        created,
			ExecuteAt:        created.Add(30 * time.Second),
			UpdatedAt:        created.Add(30*time.Second + 500*time.Millisecond),
			Payload:          map[string]any{"batch_size": float64(100), "mode": "hints", "reschedule_seconds": float64(30)},
		}
		if i%2 == 0 {
			task.Status = orchestrator_domain.StatusComplete
			task.Result = map[string]any{"deleted_count": float64(0), "mode": "hints"}
		}
		entries[i] = wal_domain.Entry[string, *orchestrator_domain.Task]{
			Operation: wal_domain.OpSet,
			Key:       id,
			Value:     task,
			Timestamp: created.UnixNano(),
		}
	}
	return entries
}

// copyBenchFile copies a file so the benchmarks never open the original.
//
// Takes source (string) which is the file to copy.
// Takes target (string) which is the path of the copy.
func copyBenchFile(b *testing.B, source, target string) {
	b.Helper()
	in, err := os.Open(source)
	require.NoError(b, err)
	defer func() { _ = in.Close() }()
	out, err := os.Create(target)
	require.NoError(b, err)
	_, err = io.Copy(out, in)
	require.NoError(b, err)
	require.NoError(b, out.Close())
}

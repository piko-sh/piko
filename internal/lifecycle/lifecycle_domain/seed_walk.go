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

package lifecycle_domain

import (
	"context"
	"io/fs"
	"sync"

	"piko.sh/piko/wdk/goroutine"
)

// seedFileMapper turns one walked file into the SeedFile to store, or reports false to
// skip it.
//
// Takes absPath (string) which identifies the file being visited.
// Takes entry (fs.DirEntry) which describes the directory entry.
//
// Returns SeedFile which describes the artefact to seed.
// Returns bool which reports whether to seed the file.
type seedFileMapper func(absPath string, entry fs.DirEntry) (SeedFile, bool)

// walkAndSeed walks the root and waits for all accepted files to finish seeding.
//
// At most the configured number of workers seed files concurrently. Walk errors are
// reported to the sink. Cancellation stops scheduling new files.
//
// Takes root (string) which is the absolute directory to walk.
// Takes plan (SeedPlan) which bounds the concurrency.
// Takes sink (SeedSink) which stores the files.
// Takes mapper (seedFileMapper) which selects and describes the files.
func (s *AssetSeeder) walkAndSeed(ctx context.Context, root string, plan SeedPlan, sink SeedSink, mapper seedFileMapper) {
	limiter := make(chan struct{}, plan.workerCount())
	var wg sync.WaitGroup

	walkErr := s.dependencies.FileSystem.WalkDir(root, func(absPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			sink.WalkFailed(ctx, absPath, err)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() {
			return nil
		}
		file, ok := mapper(absPath, entry)
		if !ok {
			return nil
		}
		select {
		case limiter <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		wg.Go(func() {
			defer func() { <-limiter }()
			seedFileGuarded(ctx, sink, file)
		})
		return nil
	})

	wg.Wait()
	if walkErr != nil && ctx.Err() == nil {
		sink.WalkFailed(ctx, root, walkErr)
	}
}

// seedFileGuarded sends a file to the sink and reports any panic as a failure for that
// file.
//
// Takes sink (SeedSink) which stores the file.
// Takes file (SeedFile) which describes it.
func seedFileGuarded(ctx context.Context, sink SeedSink, file SeedFile) {
	defer func() {
		if recovered := recover(); recovered != nil {
			sink.WalkFailed(ctx, file.AbsPath, goroutine.HandlePanicRecovery(ctx, "lifecycle.AssetSeeder.walkAndSeed", recovered))
		}
	}()
	sink.SeedFile(ctx, file)
}

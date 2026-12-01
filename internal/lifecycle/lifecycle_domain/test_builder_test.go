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
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/wdk/clock"
)

type lifecycleTestBuilder struct {
	mockClock    *clock.MockClock
	dependencies LifecycleServiceDependencies
}

func newLifecycleTestBuilder() *lifecycleTestBuilder {

	return &lifecycleTestBuilder{
		dependencies: LifecycleServiceDependencies{
			PathsConfig: LifecyclePathsConfig{
				BaseDir: "/test",
			},
		},
		mockClock: nil,
	}
}

func (b *lifecycleTestBuilder) WithWebsiteConfig(wc config.WebsiteConfig) *lifecycleTestBuilder {
	b.dependencies.WebsiteConfig = wc
	return b
}

func (b *lifecycleTestBuilder) WithBaseDir(baseDir string) *lifecycleTestBuilder {
	b.dependencies.PathsConfig.BaseDir = baseDir
	return b
}

func (b *lifecycleTestBuilder) WithFileSystem(fs FileSystem) *lifecycleTestBuilder {
	b.dependencies.FileSystem = fs
	return b
}

func (b *lifecycleTestBuilder) WithMockFileSystem() *lifecycleTestBuilder {
	b.dependencies.FileSystem = NewMockFileSystem()
	return b
}

func (b *lifecycleTestBuilder) WithWatcher(watcher FileSystemWatcher) *lifecycleTestBuilder {
	b.dependencies.WatcherAdapter = watcher
	return b
}

func (b *lifecycleTestBuilder) WithMockWatcher() *lifecycleTestBuilder {
	b.dependencies.WatcherAdapter = &MockFileSystemWatcher{}
	return b
}

func (b *lifecycleTestBuilder) WithAssetPipeline(pipeline AssetPipelinePort) *lifecycleTestBuilder {
	b.dependencies.AssetPipeline = pipeline
	return b
}

func (b *lifecycleTestBuilder) WithInterpretedOrchestrator(orchestrator InterpretedBuildOrchestrator) *lifecycleTestBuilder {
	b.dependencies.InterpretedOrchestrator = orchestrator
	return b
}

func (b *lifecycleTestBuilder) WithClock(clk clock.Clock) *lifecycleTestBuilder {
	b.dependencies.Clock = clk
	return b
}

func (b *lifecycleTestBuilder) WithMockClock() *lifecycleTestBuilder {
	mockClock := clock.NewMockClock(time.Now())
	b.mockClock = mockClock
	b.dependencies.Clock = mockClock
	return b
}

func (b *lifecycleTestBuilder) WithMockClockAt(t time.Time) *lifecycleTestBuilder {
	mockClock := clock.NewMockClock(t)
	b.mockClock = mockClock
	b.dependencies.Clock = mockClock
	return b
}

func (b *lifecycleTestBuilder) GetMockClock() *clock.MockClock {
	return b.mockClock
}

func (b *lifecycleTestBuilder) Build() LifecycleService {
	return NewLifecycleService(&b.dependencies)
}

func (b *lifecycleTestBuilder) BuildInternal(t *testing.T) *lifecycleService {
	t.Helper()
	service := NewLifecycleService(&b.dependencies)
	ls, ok := service.(*lifecycleService)
	require.True(t, ok, "expected *lifecycleService")
	return ls
}

func (b *lifecycleTestBuilder) GetDependencies() *LifecycleServiceDependencies {
	return &b.dependencies
}

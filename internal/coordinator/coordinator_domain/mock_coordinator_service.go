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

package coordinator_domain

import (
	"context"
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// MockCoordinatorService is a test double for CoordinatorService where nil function
// fields return zero values and call counts are tracked atomically.
type MockCoordinatorService struct {
	// SubscribeFunc is the function called by Subscribe.
	SubscribeFunc func(name string) (<-chan BuildNotification, UnsubscribeFunc)

	// RequestRebuildFunc is the function called by RequestRebuild.
	RequestRebuildFunc func(ctx context.Context, request coordinator_dto.PreparedRequest)

	// LastResultOrBuildFunc is the function called by LastResultOrBuild.
	LastResultOrBuildFunc func(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)

	// GetOrBuildProjectFunc is the function called by GetOrBuildProject.
	GetOrBuildProjectFunc func(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)

	// GetOrBuildGenerationFunc supplies generation results when set, overriding
	// GetOrBuildProjectFunc.
	GetOrBuildGenerationFunc func(ctx context.Context, request coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error)

	// StyleImportersFunc is the function called by StyleImporters.
	StyleImportersFunc func(stylesheet string) []string

	// ImportedStylesheetsFunc is the function called by ImportedStylesheets.
	ImportedStylesheetsFunc func() []string

	// ForgetComponentStylesFunc is the function called by ForgetComponentStyles.
	ForgetComponentStylesFunc func(component string)

	// GetLastSuccessfulBuildFunc is the function called by GetLastSuccessfulBuild.
	GetLastSuccessfulBuildFunc func() (*annotator_dto.ProjectAnnotationResult, bool)

	// InvalidateFunc is the function called by Invalidate.
	InvalidateFunc func(ctx context.Context) error

	// ShutdownFunc is the function called by Shutdown.
	ShutdownFunc func(ctx context.Context)

	// SubscribeCallCount tracks how many times Subscribe was called.
	SubscribeCallCount atomic.Int64

	// RequestRebuildCallCount tracks how many times RequestRebuild was called.
	RequestRebuildCallCount atomic.Int64

	// LastResultOrBuildCallCount tracks how many times LastResultOrBuild was called.
	LastResultOrBuildCallCount atomic.Int64

	// GetOrBuildProjectCallCount tracks how many times GetOrBuildProject was called.
	GetOrBuildProjectCallCount atomic.Int64

	// GetOrBuildGenerationCallCount counts calls to GetOrBuildGeneration.
	GetOrBuildGenerationCallCount atomic.Int64

	// GetLastSuccessfulBuildCallCount tracks how many times GetLastSuccessfulBuild was
	// called.
	GetLastSuccessfulBuildCallCount atomic.Int64

	// InvalidateCallCount tracks how many times Invalidate was called.
	InvalidateCallCount atomic.Int64

	// ShutdownCallCount tracks how many times Shutdown was called.
	ShutdownCallCount atomic.Int64
}

var (
	_ CoordinatorService = (*MockCoordinatorService)(nil)
)

// Subscribe registers a listener for build notifications.
//
// Takes name (string) which identifies the subscriber.
//
// Returns (<-chan BuildNotification, UnsubscribeFunc), or a closed channel and no-op func
// if SubscribeFunc is nil.
func (m *MockCoordinatorService) Subscribe(name string) (<-chan BuildNotification, UnsubscribeFunc) {
	m.SubscribeCallCount.Add(1)
	if m.SubscribeFunc != nil {
		return m.SubscribeFunc(name)
	}
	notificationChannel := make(chan BuildNotification)
	close(notificationChannel)
	return notificationChannel, func() {}
}

// RequestRebuild schedules a build after a debounce period.
//
// Takes request (coordinator_dto.PreparedRequest) which describes the build.
func (m *MockCoordinatorService) RequestRebuild(ctx context.Context, request coordinator_dto.PreparedRequest) {
	m.RequestRebuildCallCount.Add(1)
	if m.RequestRebuildFunc != nil {
		m.RequestRebuildFunc(ctx, request)
	}
}

// LastResultOrBuild returns the last successful build result, building on a cold start.
//
// Takes request (coordinator_dto.PreparedRequest) which describes the cold-start build.
//
// Returns *annotator_dto.ProjectAnnotationResult which holds the callback's result, or
// nil without a callback.
// Returns error when the configured callback fails.
func (m *MockCoordinatorService) LastResultOrBuild(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	m.LastResultOrBuildCallCount.Add(1)
	if m.LastResultOrBuildFunc != nil {
		return m.LastResultOrBuildFunc(ctx, request)
	}
	return nil, nil
}

// GetOrBuildProject retrieves a cached build result or triggers a new build.
//
// Takes request (coordinator_dto.PreparedRequest) which describes the build.
//
// Returns *annotator_dto.ProjectAnnotationResult which holds the callback's result, or
// nil without a callback.
// Returns error when the configured callback fails.
func (m *MockCoordinatorService) GetOrBuildProject(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	m.GetOrBuildProjectCallCount.Add(1)
	if m.GetOrBuildProjectFunc != nil {
		return m.GetOrBuildProjectFunc(ctx, request)
	}
	return nil, nil
}

// GetOrBuildGeneration uses the generation callback when available.
//
// With only a project callback, the outcome carries a zero generation. Without either
// callback, the outcome is empty.
//
// Takes request (coordinator_dto.PreparedRequest) which describes the build.
//
// Returns coordinator_dto.BuildOutcome which holds the result and generation supplied by
// the callback.
// Returns error when the selected callback fails.
func (m *MockCoordinatorService) GetOrBuildGeneration(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (coordinator_dto.BuildOutcome, error) {
	m.GetOrBuildGenerationCallCount.Add(1)
	if m.GetOrBuildGenerationFunc != nil {
		return m.GetOrBuildGenerationFunc(ctx, request)
	}
	if m.GetOrBuildProjectFunc != nil {
		result, err := m.GetOrBuildProjectFunc(ctx, request)
		return coordinator_dto.BuildOutcome{Result: result, Generation: coordinator_dto.BuildGeneration{}}, err
	}
	return coordinator_dto.BuildOutcome{}, nil
}

// StyleImporters returns the components importing a stylesheet.
//
// Takes stylesheet (string) which is the stylesheet's absolute path.
//
// Returns []string which lists the callback's importers, or is nil without a callback.
func (m *MockCoordinatorService) StyleImporters(stylesheet string) []string {
	if m.StyleImportersFunc != nil {
		return m.StyleImportersFunc(stylesheet)
	}
	return nil
}

// ImportedStylesheets returns every imported stylesheet.
//
// Returns []string which lists the callback's stylesheets, or is nil without a callback.
func (m *MockCoordinatorService) ImportedStylesheets() []string {
	if m.ImportedStylesheetsFunc != nil {
		return m.ImportedStylesheetsFunc()
	}
	return nil
}

// ForgetComponentStyles drops a component's stylesheet imports.
//
// Takes component (string) which is the component's absolute source path.
func (m *MockCoordinatorService) ForgetComponentStyles(component string) {
	if m.ForgetComponentStylesFunc != nil {
		m.ForgetComponentStylesFunc(component)
	}
}

// GetLastSuccessfulBuild returns the most recent successful build from memory.
//
// Returns (*ProjectAnnotationResult, bool), or (nil, false) if GetLastSuccessfulBuildFunc
// is nil.
func (m *MockCoordinatorService) GetLastSuccessfulBuild() (*annotator_dto.ProjectAnnotationResult, bool) {
	m.GetLastSuccessfulBuildCallCount.Add(1)
	if m.GetLastSuccessfulBuildFunc != nil {
		return m.GetLastSuccessfulBuildFunc()
	}
	return nil, false
}

// Invalidate clears the build cache.
//
// Returns error, or nil if InvalidateFunc is nil.
func (m *MockCoordinatorService) Invalidate(ctx context.Context) error {
	m.InvalidateCallCount.Add(1)
	if m.InvalidateFunc != nil {
		return m.InvalidateFunc(ctx)
	}
	return nil
}

// Shutdown performs a graceful shutdown of the coordinator service.
func (m *MockCoordinatorService) Shutdown(ctx context.Context) {
	m.ShutdownCallCount.Add(1)
	if m.ShutdownFunc != nil {
		m.ShutdownFunc(ctx)
	}
}

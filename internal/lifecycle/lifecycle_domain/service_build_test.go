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
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

func TestPublishBuild_DroppedBuildsRequestOneRecoveryRebuildAtATime(t *testing.T) {
	t.Parallel()
	coordinator := &coordinator_domain.MockCoordinatorService{}
	orchestrator := &MockInterpretedOrchestrator{IsInitialisedFunc: func() bool { return true }}
	service := newGenerationTestService(t, coordinator, orchestrator)
	generation := func(seq uint64, kind coordinator_dto.RequestKind) coordinator_dto.BuildGeneration {
		return coordinator_dto.BuildGeneration{Seq: seq, Kind: kind}
	}
	result := &annotator_dto.ProjectAnnotationResult{}

	service.publishBuild(t.Context(), newTargetedUpdate(result, generation(10, coordinator_dto.RequestTargeted), nil, false))
	service.publishBuild(t.Context(), newTargetedUpdate(result, generation(4, coordinator_dto.RequestTargeted), nil, false))
	service.publishBuild(t.Context(), newTargetedUpdate(result, generation(5, coordinator_dto.RequestTargeted), nil, false))

	assert.Equal(t, int64(1), coordinator.RequestRebuildCallCount.Load(), "dropped builds share one outstanding recovery")

	service.publishBuild(t.Context(), NewFullUpdate(result, generation(6, coordinator_dto.RequestFull)))

	assert.Equal(t, int64(2), coordinator.RequestRebuildCallCount.Load(),
		"a full build that reaches the publisher answers the request; if it is dropped too, it asks again")
}

func TestPublishBuild_AnAppliedFullBuildAsksForNothing(t *testing.T) {
	t.Parallel()
	coordinator := &coordinator_domain.MockCoordinatorService{}
	orchestrator := &MockInterpretedOrchestrator{IsInitialisedFunc: func() bool { return true }}
	service := newGenerationTestService(t, coordinator, orchestrator)

	service.publishBuild(t.Context(), NewFullUpdate(&annotator_dto.ProjectAnnotationResult{},
		coordinator_dto.BuildGeneration{Seq: 1, Kind: coordinator_dto.RequestFull}))

	assert.Zero(t, coordinator.RequestRebuildCallCount.Load())
}

func TestProcessBuildNotification_AFullBuildOlderThanAnAppliedTargetedBuildIsDropped(t *testing.T) {
	var (
		mu      sync.Mutex
		applied []string
	)
	record := func(kind string) {
		mu.Lock()
		defer mu.Unlock()
		applied = append(applied, kind)
	}
	targeted := &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 1}
	coordinator := &coordinator_domain.MockCoordinatorService{
		GetOrBuildProjectFunc: func(context.Context, coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
			return targeted, nil
		},
		GetOrBuildGenerationFunc: func(context.Context, coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error) {
			return coordinator_dto.BuildOutcome{
				Result:     targeted,
				Generation: coordinator_dto.BuildGeneration{Seq: 4, Kind: coordinator_dto.RequestTargeted},
			}, nil
		},
	}
	service := newGenerationTestService(t, coordinator, &MockInterpretedOrchestrator{
		IsInitialisedFunc: func() bool { return true },
		MarkDirtyFunc: func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error {
			record("full")
			return nil
		},
		MarkComponentsDirtyFunc: func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error {
			record("targeted")
			return nil
		},
	})

	service.runTargetedRebuild(t.Context(), "pages/page0.pk", []string{"pages/page0.pk"}, false)
	service.processBuildNotification(t.Context(), coordinator_domain.BuildNotification{
		Result:     &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 4},
		Generation: coordinator_dto.BuildGeneration{Seq: 3, Kind: coordinator_dto.RequestFull},
	})

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"targeted"}, applied, "the older full build must be dropped, not applied over the newer one")
	assert.Equal(t, int64(1), coordinator.RequestRebuildCallCount.Load(),
		"the dropped full build's other changes are recovered by a fresh full rebuild")
}

func newGenerationTestService(t *testing.T, coordinator *coordinator_domain.MockCoordinatorService, orchestrator *MockInterpretedOrchestrator) *lifecycleService {
	t.Helper()
	dependencies := newLifecycleTestBuilder().GetDependencies()
	dependencies.PathsConfig.BaseDir = "/project"
	dependencies.PathsConfig.PagesSourceDir = "pages"
	dependencies.InterpretedOrchestrator = orchestrator
	dependencies.Publisher = NewGenerationPublisher(GenerationPublisherDependencies{
		Orchestrator: orchestrator,
		Runners:      nil,
		Routes:       nil,
		Views:        nil,
		Notifier:     nil,
	})
	dependencies.CoordinatorService = coordinator
	dependencies.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test-module" },
		GetBaseDirFunc:    func() string { return "/project" },
	}
	dependencies.FileSystem = NewMockFileSystem()
	service := mustBuildLifecycleService(t, dependencies)
	for index := range 4 {
		service.addEntryPointIfNotExists(context.Background(), annotator_dto.EntryPoint{Path: fmt.Sprintf("test-module/pages/page%d.pk", index), IsPage: true, IsPublic: true})
	}
	return service
}

type fakeStyleDependencies struct {
	imports map[string][]string
	mu      sync.Mutex
}

func (f *fakeStyleDependencies) StyleImporters(stylesheet string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var importers []string
	for component, stylesheets := range f.imports {
		if slices.Contains(stylesheets, stylesheet) {
			importers = append(importers, component)
		}
	}
	slices.Sort(importers)
	return importers
}

func (f *fakeStyleDependencies) ImportedStylesheets() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var union []string
	for _, stylesheets := range f.imports {
		union = append(union, stylesheets...)
	}
	slices.Sort(union)
	return slices.Compact(union)
}

func (f *fakeStyleDependencies) ForgetComponentStyles(component string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.imports, component)
}

func withStyleImports(service *lifecycleService, component string, stylesheets ...string) {
	fake, ok := service.styleDependencies.(*fakeStyleDependencies)
	if !ok {
		fake = &fakeStyleDependencies{imports: map[string][]string{}}
		service.styleDependencies = fake
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.imports[component] = stylesheets
}

func newStyleDependenciesTestService() *lifecycleService {
	return &lifecycleService{
		fs:          &MockFileSystem{},
		pathsConfig: LifecyclePathsConfig{BaseDir: "/proj"},
	}
}

func TestProjectRelPath(t *testing.T) {
	t.Parallel()

	ls := newStyleDependenciesTestService()

	tests := []struct {
		name    string
		absPath string
		want    string
	}{
		{name: "inside root", absPath: "/proj/assets/x.css", want: "assets/x.css"},
		{name: "outside root", absPath: "/other/x.css", want: ""},
		{name: "dot-dot prefixed directory name stays local", absPath: "/proj/..cache/x.css", want: "..cache/x.css"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, ls.projectRelPath(testCase.absPath))
		})
	}
}

func TestAbsoluteProjectPath(t *testing.T) {
	t.Parallel()

	ls := newStyleDependenciesTestService()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "absolute path is cleaned", input: "/proj/lib/./theme.css", want: "/proj/lib/theme.css"},
		{name: "relative path joins the root", input: "lib/./theme.css", want: "/proj/lib/theme.css"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, ls.absoluteProjectPath(testCase.input))
		})
	}
}

func TestImportersOfStyleReadsTheRecord(t *testing.T) {
	t.Parallel()

	ls := newStyleDependenciesTestService()
	withStyleImports(ls, "/proj/pages/index.pk", "/proj/lib/theme.css")
	withStyleImports(ls, "/proj/pages/about.pk", "/proj/lib/theme.css")

	assert.Equal(t, []string{"pages/about.pk", "pages/index.pk"}, ls.importersOfStyle("lib/theme.css"),
		"a project-relative watcher path finds the same importers")
	assert.Equal(t, []string{"pages/about.pk", "pages/index.pk"}, ls.importersOfStyle("/proj/lib/theme.css"))
	assert.Equal(t, []string{"/proj/lib/theme.css"}, ls.allWatchedStyleFiles())
}

func TestStyleLookupsWithoutARecord(t *testing.T) {
	t.Parallel()

	ls := newStyleDependenciesTestService()

	assert.Nil(t, ls.importersOfStyle("/proj/lib/theme.css"))
	assert.Nil(t, ls.allWatchedStyleFiles())
	ls.forgetComponentStyles("pages/index.pk")
}

func TestForgetComponentStylesDropsTheEntry(t *testing.T) {
	t.Parallel()

	ls := newStyleDependenciesTestService()
	withStyleImports(ls, "/proj/pages/old.pk", "/proj/lib/theme.css")

	ls.forgetComponentStyles("pages/old.pk")

	assert.Nil(t, ls.importersOfStyle("/proj/lib/theme.css"))
	assert.Nil(t, ls.allWatchedStyleFiles())
}

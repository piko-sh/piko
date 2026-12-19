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
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/safedisk"
)

func newTestGenerationFileStore(t *testing.T) (*SandboxGenerationFileStore, string) {
	t.Helper()
	root := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	store, err := NewSandboxGenerationFileStore(sandbox)
	require.NoError(t, err)
	return store, root
}

func TestSandboxGenerationFileStore_WritesRenamesAndRemoves(t *testing.T) {
	t.Parallel()

	store, root := newTestGenerationFileStore(t)

	require.NoError(t, store.WriteFile(t.Context(), "dist/pages/a/generated.go.tmp", []byte("package a")))
	exists, err := store.Exists("dist/pages/a")
	require.NoError(t, err)
	assert.True(t, exists, "missing parent directories are created")

	require.NoError(t, store.Rename("dist/pages/a/generated.go.tmp", "dist/pages/a/generated.go"))
	content, err := os.ReadFile(filepath.Join(root, "dist", "pages", "a", "generated.go"))
	require.NoError(t, err)
	assert.Equal(t, "package a", string(content))
	info, err := os.Stat(filepath.Join(root, "dist", "pages", "a", "generated.go"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(generator_domain.FilePermission), info.Mode().Perm())

	exists, err = store.Exists("dist/pages/a/generated.go.tmp")
	require.NoError(t, err)
	assert.False(t, exists)

	require.NoError(t, store.Remove("dist/pages/a/generated.go"))
	require.NoError(t, store.Remove("dist/pages/a"))
	require.NoError(t, store.WriteFile(t.Context(), "dist/pages/b/x.bin", []byte("x")))
	require.NoError(t, store.RemoveAll("dist/pages"))
	exists, err = store.Exists("dist/pages")
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestSandboxGenerationFileStore_StaysInsideTheProject(t *testing.T) {
	t.Parallel()

	store, _ := newTestGenerationFileStore(t)

	require.Error(t, store.WriteFile(t.Context(), "../outside.go", []byte("package outside")))
}

func TestSandboxGenerationFileStore_ACancelledWriteWritesNothing(t *testing.T) {
	t.Parallel()

	store, _ := newTestGenerationFileStore(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("abandoned")
	cancel(cause)

	require.ErrorIs(t, store.WriteFile(ctx, "dist/x.bin", []byte("x")), cause)
	exists, err := store.Exists("dist")
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestNewSandboxGenerationFileStore_RequiresASandbox(t *testing.T) {
	t.Parallel()

	_, err := NewSandboxGenerationFileStore(nil)

	require.ErrorIs(t, err, errNoGenerationSandbox)
}

func TestSandboxGenerationFileStore_HoldsContent(t *testing.T) {
	t.Parallel()

	store, root := newTestGenerationFileStore(t)
	require.NoError(t, store.WriteFile(t.Context(), "dist/pages/a/generated.go", []byte("package a")))
	require.NoError(t, store.WriteFile(t.Context(), "dist/empty.bin", nil))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "dist", "directory"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "dist", "wrong_mode.go"), []byte("package a"), 0o600))

	tests := []struct {
		name    string
		path    string
		content string
		want    bool
	}{
		{name: "identical bytes", path: "dist/pages/a/generated.go", content: "package a", want: true},
		{name: "same size, different bytes", path: "dist/pages/a/generated.go", content: "package b", want: false},
		{name: "different size", path: "dist/pages/a/generated.go", content: "package ab", want: false},
		{name: "missing file", path: "dist/pages/b/generated.go", content: "package a", want: false},
		{name: "empty file", path: "dist/empty.bin", content: "", want: true},
		{name: "a directory", path: "dist/directory", content: "", want: false},
		{name: "another file mode", path: "dist/wrong_mode.go", content: "package a", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			holds, err := store.HoldsContent(tt.path, []byte(tt.content))

			require.NoError(t, err)
			assert.Equal(t, tt.want, holds)
		})
	}
}

func TestSandboxGenerationFileStore_ReadFile(t *testing.T) {
	t.Parallel()

	store, _ := newTestGenerationFileStore(t)
	require.NoError(t, store.WriteFile(t.Context(), "dist/.piko-generation", []byte("record")))

	tests := []struct {
		wantErr error
		name    string
		path    string
		want    string
		limit   int64
	}{
		{name: "a file within the limit is read", path: "dist/.piko-generation", limit: 64, want: "record"},
		{name: "a missing file is reported as missing", path: "dist/.piko-commit.journal", limit: 64, wantErr: fs.ErrNotExist},
		{name: "a file over the limit is refused", path: "dist/.piko-generation", limit: 3, wantErr: safedisk.ErrFileExceedsLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data, err := store.ReadFile(tt.path, tt.limit)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(data))
		})
	}
}

func TestSandboxGenerationFileStore_WriteFileNeverReplacesAnExistingFile(t *testing.T) {
	t.Parallel()

	store, root := newTestGenerationFileStore(t)
	require.NoError(t, store.WriteFile(t.Context(), "dist/x.bin.piko-gen-1-a.tmp", []byte("first")))

	err := store.WriteFile(t.Context(), "dist/x.bin.piko-gen-1-a.tmp", []byte("second"))

	require.ErrorIs(t, err, fs.ErrExist)
	content, readErr := os.ReadFile(filepath.Join(root, "dist", "x.bin.piko-gen-1-a.tmp"))
	require.NoError(t, readErr)
	assert.Equal(t, "first", string(content))
}

func TestSandboxGenerationFileStore_KeepCopyLeavesTheFileInPlace(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		options []safedisk.Option
	}{
		{name: "hard link"},
		{name: "copy where links are refused", options: []safedisk.Option{safedisk.WithRequireSingleLink()}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(root, "dist"), 0o750))
			require.NoError(t, os.WriteFile(filepath.Join(root, "dist", "manifest.bin"), []byte("manifest v1"), 0o640))
			sandbox, err := safedisk.NewNoOpSandboxWithOptions(root, safedisk.ModeReadWrite, tc.options...)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sandbox.Close() })
			store, err := NewSandboxGenerationFileStore(sandbox)
			require.NoError(t, err)

			require.NoError(t, store.KeepCopy("dist/manifest.bin", "dist/manifest.bin.piko-gen-2-a.bak"))
			require.ErrorIs(t, store.KeepCopy("dist/manifest.bin", "dist/manifest.bin.piko-gen-2-a.bak"), fs.ErrExist)

			for _, name := range []string{"manifest.bin", "manifest.bin.piko-gen-2-a.bak"} {
				content, readErr := os.ReadFile(filepath.Join(root, "dist", name))
				require.NoError(t, readErr)
				assert.Equal(t, "manifest v1", string(content), name)
			}
		})
	}
}

func TestSandboxGenerationFileStore_SyncsADirectory(t *testing.T) {
	t.Parallel()

	store, _ := newTestGenerationFileStore(t)
	require.NoError(t, store.WriteFile(t.Context(), "dist/pages/a/generated.go", []byte("package a")))

	require.NoError(t, store.SyncDirectory("dist/pages/a"))
	require.Error(t, store.SyncDirectory("dist/missing"))
}

func TestSandboxGenerationFileStore_RemoveAllNeverReachesThroughASymbolicLink(t *testing.T) {
	t.Parallel()

	constructors := map[string]func(string, safedisk.Mode) (safedisk.Sandbox, error){
		"sandbox":       safedisk.NewSandbox,
		"no-op sandbox": safedisk.NewNoOpSandbox,
	}
	for name, construct := range constructors {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			source := filepath.Join(root, "components", "orphan", "source.pk")
			require.NoError(t, os.MkdirAll(filepath.Dir(source), 0o750))
			require.NoError(t, os.WriteFile(source, []byte("<template></template>"), 0o600))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "dist"), 0o750))
			require.NoError(t, os.Symlink(filepath.Join("..", "components"), filepath.Join(root, "dist", "components")))
			sandbox, err := construct(root, safedisk.ModeReadWrite)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sandbox.Close() })
			store, err := NewSandboxGenerationFileStore(sandbox)
			require.NoError(t, err)

			err = store.RemoveAll("dist/components/orphan")

			require.ErrorIs(t, err, errSymlinkedGenerationPath)
			assert.FileExists(t, source)
		})
	}
}

func TestSandboxGenerationFileStore_ListFilesDoesNotFollowSymbolicLinks(t *testing.T) {
	t.Parallel()

	store, root := newTestGenerationFileStore(t)
	require.NoError(t, store.WriteFile(t.Context(), "dist/pages/a/generated.go", []byte("package a")))
	require.NoError(t, store.WriteFile(t.Context(), "dist/manifest.bin", []byte("manifest")))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "components"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "components", "card.pk"), []byte("card"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join("..", "components"), filepath.Join(root, "dist", "components")))

	files, err := store.ListFiles("dist")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"dist/manifest.bin", "dist/pages/a/generated.go"}, files)

	missing, err := store.ListFiles("absent")
	require.NoError(t, err)
	assert.Empty(t, missing)
}

const (
	commitTestModule = "example.com/site"
)

var (
	errInjectedFault = errors.New("injected write fault")
)

type faultPlan struct {
	failure []string
	log     []string
	writes  atomic.Int64
	failAt  int64
	crashAt int64
	mu      sync.Mutex
}

func (p *faultPlan) write(operation, target string) error {
	position := p.writes.Add(1)
	p.mu.Lock()
	p.log = append(p.log, operation+" "+target)
	p.mu.Unlock()
	if p.crashAt > 0 && position >= p.crashAt {
		return fmt.Errorf("%s %s after the process died: %w", operation, target, errInjectedFault)
	}
	if p.failAt > 0 && position == p.failAt {
		p.mu.Lock()
		p.failure = append(p.failure, fmt.Sprintf("%d %s %s", position, operation, target))
		p.mu.Unlock()
		return fmt.Errorf("%s %s: %w", operation, target, errInjectedFault)
	}
	return nil
}

type faultingSandbox struct {
	safedisk.Sandbox
	plan *faultPlan
}

func (s *faultingSandbox) OpenFile(name string, flag int, perm fs.FileMode) (safedisk.FileHandle, error) {
	if flag&os.O_CREATE != 0 {
		if err := s.plan.write("create", name); err != nil {
			return nil, err
		}
	}
	return s.Sandbox.OpenFile(name, flag, perm)
}

func (s *faultingSandbox) MkdirAll(name string, perm fs.FileMode) error {
	if err := s.plan.write("mkdir", name); err != nil {
		return err
	}
	return s.Sandbox.MkdirAll(name, perm)
}

func (s *faultingSandbox) Remove(name string) error {
	if err := s.plan.write("remove", name); err != nil {
		return err
	}
	return s.Sandbox.Remove(name)
}

func (s *faultingSandbox) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if err := s.plan.write("write", name); err != nil {
		return err
	}
	return s.Sandbox.WriteFile(name, data, perm)
}

func (s *faultingSandbox) WriteFileAtomic(name string, data []byte, perm fs.FileMode) error {
	if err := s.plan.write("write-atomic", name); err != nil {
		return err
	}
	return s.Sandbox.WriteFileAtomic(name, data, perm)
}

func (s *faultingSandbox) Rename(oldpath, newpath string) error {
	if err := s.plan.write("rename", newpath); err != nil {
		return err
	}
	return s.Sandbox.Rename(oldpath, newpath)
}

func (s *faultingSandbox) RemoveAll(name string) error {
	if err := s.plan.write("remove-all", name); err != nil {
		return err
	}
	return s.Sandbox.RemoveAll(name)
}

type recordingRegistry struct {
	plan      *faultPlan
	artefacts map[string]string
	mu        sync.Mutex
}

func newRecordingRegistry(plan *faultPlan) *recordingRegistry {
	return &recordingRegistry{plan: plan, artefacts: make(map[string]string)}
}

func (r *recordingRegistry) service() *registry_domain.MockRegistryService {
	return &registry_domain.MockRegistryService{
		UpsertArtefactFunc: func(
			_ context.Context,
			artefactID, _ string,
			sourceData io.Reader,
			_ string,
			_ []registry_dto.NamedProfile,
		) (*registry_dto.ArtefactMeta, error) {
			content, err := io.ReadAll(sourceData)
			if err != nil {
				return nil, err
			}
			if err := r.upsert(artefactID, content); err != nil {
				return nil, err
			}
			return &registry_dto.ArtefactMeta{ID: artefactID}, nil
		},
	}
}

func (r *recordingRegistry) upsert(artefactID string, content []byte) error {
	if err := r.plan.write("upsert", artefactID); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.artefacts[artefactID] = string(content)
	return nil
}

func (r *recordingRegistry) snapshot() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.artefacts)
}

type recordingSEOService struct {
	registry *recordingRegistry
}

func (s *recordingSEOService) GenerateArtefacts(_ context.Context, view *seo_dto.ProjectView) error {
	return s.registry.upsert("sitemap.xml", fmt.Appendf(nil, "%d components", len(view.Components)))
}

type countingSEOViewTranslator struct{}

func (countingSEOViewTranslator) Translate(result *annotator_dto.ProjectAnnotationResult) *seo_dto.ProjectView {
	view := &seo_dto.ProjectView{}
	for range result.ComponentResults {
		view.Components = append(view.Components, seo_dto.ComponentView{})
	}
	return view
}

type fixedCoordinator struct {
	result *annotator_dto.ProjectAnnotationResult
}

func (c *fixedCoordinator) LastResultOrBuild(context.Context, coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
	return c.result, nil
}

type variantEmitterFactory struct {
	variant string
}

func (f *variantEmitterFactory) NewEmitter() generator_domain.CodeEmitterPort {
	return &variantEmitter{variant: f.variant}
}

type variantEmitter struct {
	variant string
}

func (e *variantEmitter) EmitCode(_ context.Context, _ *annotator_dto.AnnotationResult, _ *midend_dto.CompileResult, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	return fmt.Appendf(nil, "package %s\n\nconst variant = %q\n", request.PackageName, e.variant), nil, nil
}

func (*variantEmitter) EmissionStats() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{}
}

type commitScenario struct {
	plan         *faultPlan
	registry     *recordingRegistry
	lastStaged   *generator_domain.StagedGeneration
	emitters     generator_domain.CodeEmitterFactoryPort
	reuse        func(t *testing.T) *generator_domain.PageOutputReuse
	entryKeys    map[string]string
	policy       *generator_dto.EmissionPolicy
	baseDir      string
	lastManifest generator_domain.StagedFile
}

func (s *commitScenario) outputReuse(t *testing.T) *generator_domain.PageOutputReuse {
	t.Helper()
	if s.reuse == nil {
		return generator_domain.NewAlwaysRegenerate()
	}
	return s.reuse(t)
}

func (s *commitScenario) emitterFactory(variant string) generator_domain.CodeEmitterFactoryPort {
	if s.emitters == nil {
		return &variantEmitterFactory{variant: variant}
	}
	return s.emitters
}

func (s *commitScenario) emissionPolicy() generator_dto.EmissionPolicy {
	if s.policy == nil {
		return generator_dto.ProductionPolicy(generator_dto.EmissionSettings{})
	}
	return *s.policy
}

func newCommitScenario(t *testing.T) *commitScenario {
	t.Helper()
	plan := &faultPlan{}
	return &commitScenario{plan: plan, registry: newRecordingRegistry(plan), baseDir: t.TempDir()}
}

func (s *commitScenario) writeTranslations(t *testing.T, variant string) {
	t.Helper()
	localesDir := filepath.Join(s.baseDir, "locales")
	require.NoError(t, os.MkdirAll(localesDir, 0o750))
	content := fmt.Appendf(nil, `{"greeting": "hello %s"}`, variant)
	require.NoError(t, os.WriteFile(filepath.Join(localesDir, "en.json"), content, 0o600))
}

func (s *commitScenario) component(name string, isPage bool) (*annotator_dto.VirtualComponent, *annotator_dto.AnnotationResult) {
	hashedName := "pages_" + name + "_1a2b3c4d"
	sourcePath := filepath.Join(s.baseDir, "pages", name+".pk")
	vc := &annotator_dto.VirtualComponent{
		HashedName:             hashedName,
		CanonicalGoPackagePath: commitTestModule + "/dist/pages/" + hashedName,
		IsPage:                 isPage,
		Source:                 &annotator_dto.ParsedComponent{SourcePath: sourcePath, ComponentType: "page", Script: &annotator_dto.ParsedScript{}},
		VirtualGoFilePath:      filepath.Join(s.baseDir, "dist", "pages", hashedName, "generated.go"),
	}
	result := &annotator_dto.AnnotationResult{AnnotatedAST: &ast_domain.TemplateAST{SourcePath: &sourcePath}}
	return vc, result
}

func (s *commitScenario) project(variant string, withAbout bool) *annotator_dto.ProjectAnnotationResult {
	module := &annotator_dto.VirtualModule{
		Graph:            &annotator_dto.ComponentGraph{PathToHashedName: map[string]string{}},
		ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
		ActionManifest: &annotator_dto.ActionManifest{
			Actions: []annotator_dto.ActionDefinition{{
				Name:        "user." + variant,
				PackagePath: commitTestModule + "/actions/user",
				PackageName: "user",
				StructName:  "Action" + variant,
				HTTPMethod:  "POST",
				HasError:    true,
			}},
		},
	}
	result := &annotator_dto.ProjectAnnotationResult{
		VirtualModule:     module,
		ComponentResults:  map[string]*annotator_dto.AnnotationResult{},
		AllSourceContents: map[string][]byte{},
		EntryKeys:         maps.Clone(s.entryKeys),
	}
	add := func(vc *annotator_dto.VirtualComponent, annotation *annotator_dto.AnnotationResult) {
		annotation.VirtualModule = module
		module.ComponentsByHash[vc.HashedName] = vc
		module.Graph.PathToHashedName[vc.Source.SourcePath] = vc.HashedName
		result.ComponentResults[vc.HashedName] = annotation
	}
	index, indexAnnotation := s.component("index", true)
	indexAnnotation.ClientScript = "export function hello() { return '" + variant + "'; }"
	add(index, indexAnnotation)
	if withAbout {
		add(s.component("about", true))
	}
	blog, blogAnnotation := s.component("blog", true)
	blog.Source.HasCollection = true
	blog.Source.CollectionName = "blog"
	blog.VirtualInstances = []annotator_dto.VirtualPageInstance{{
		Slug: "first",
		InitialProps: map[string]any{
			"page":       map[string]any{"title": "First " + variant},
			"rawContent": "the first post, " + variant,
		},
	}}
	add(blog, blogAnnotation)
	return result
}

func (s *commitScenario) sandbox(t *testing.T, root string) safedisk.Sandbox {
	t.Helper()
	require.NoError(t, os.MkdirAll(root, 0o750))
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	return &faultingSandbox{Sandbox: sandbox, plan: s.plan}
}

func (s *commitScenario) generator(t *testing.T, variant string, withAbout bool, scripts *PKJSEmitter) generator_domain.GeneratorService {
	t.Helper()
	source, err := safedisk.NewNoOpSandbox(s.baseDir, safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = source.Close() })
	generatedFiles, err := NewSandboxGenerationFileStore(source)
	require.NoError(t, err)
	resolver := &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return commitTestModule },
		GetBaseDirFunc:    func() string { return s.baseDir },
	}
	service, err := generator_domain.NewGeneratorService(
		generator_domain.GeneratorPathsConfig{BaseDir: s.baseDir, PagesSourceDir: "pages"},
		"en",
		generator_domain.GeneratorPorts{
			GeneratedFiles:     generatedFiles,
			Coordinator:        &fixedCoordinator{result: s.project(variant, withAbout)},
			Resolver:           resolver,
			RegisterEmitter:    NewRegisterEmitter(),
			CodeEmitterFactory: s.emitterFactory(variant),
			CollectionEmitter:  NewDrivenCollectionEmitter(collection_adapters.NewPeriwinkleEncoder(), commitTestModule),
			SearchIndexEmitter: NewDrivenSearchIndexEmitter(search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder()), commitTestModule),
			PKJSEmitter:        scripts,
			I18nEmitter: NewDrivenI18nEmitter(I18nEmitterConfig{
				BaseDir:       "",
				I18nSourceDir: "locales",
				DefaultLocale: "en",
			}, source),
			ActionGenerator:   NewActionGeneratorAdapter(),
			SEOViewTranslator: countingSEOViewTranslator{},
			OutputReuse:       s.outputReuse(t),
			BaseSandbox:       s.sandbox(t, s.baseDir),
		},
		s.emissionPolicy(),
		generator_domain.WithGenerationSequence(s.generations(t)),
	)
	require.NoError(t, err)
	return service
}

func (s *commitScenario) generations(t *testing.T) *generator_domain.GenerationSequence {
	t.Helper()
	project, err := safedisk.NewNoOpSandbox(s.baseDir, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = project.Close() })
	files, err := NewSandboxGenerationFileStore(project)
	require.NoError(t, err)
	sequence, err := generator_domain.PersistedGenerationSequence(files)
	require.NoError(t, err)
	return sequence
}

func (s *commitScenario) build(t *testing.T, variant string, withAbout bool) error {
	t.Helper()
	ctx := t.Context()
	s.writeTranslations(t, variant)
	scripts, err := NewPKJSEmitter(s.registry.service())
	require.NoError(t, err)
	service := s.generator(t, variant, withAbout, scripts)

	writesBefore := s.plan.writes.Load()
	staged, err := service.GenerateProject(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, writesBefore, s.plan.writes.Load(), "generation stages its output and writes nothing")

	files, err := NewSandboxGenerationFileStore(s.sandbox(t, s.baseDir))
	require.NoError(t, err)
	committer, err := generator_domain.NewGenerationCommitter(generator_domain.GenerationCommitPorts{
		Files:   files,
		Scripts: scripts,
		SEO:     &recordingSEOService{registry: s.registry},
	})
	require.NoError(t, err)
	encodedManifest, err := pagecontract_adapters.EncodeManifest(staged.Manifest)
	require.NoError(t, err)
	manifest := generator_domain.StagedFile{Path: "dist/manifest.bin", Content: encodedManifest}
	s.lastStaged = staged
	s.lastManifest = manifest
	return committer.Commit(ctx, staged, manifest)
}

func (s *commitScenario) distSnapshot(t *testing.T) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	distDir := filepath.Join(s.baseDir, "dist")
	err := filepath.WalkDir(distDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(distDir, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			snapshot[relative+"/"] = ""
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snapshot[relative] = string(content)
		return nil
	})
	require.NoError(t, err)
	return snapshot
}

func differingKeys(before, after map[string]string) []string {
	var differences []string
	for key, value := range before {
		if afterValue, ok := after[key]; !ok {
			differences = append(differences, "removed "+key)
		} else if afterValue != value {
			differences = append(differences, "changed "+key)
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			differences = append(differences, "added "+key)
		}
	}
	slices.Sort(differences)
	return differences
}

func TestGenerationCommit_FailedBuildLeavesThePreviousDistAndRegistry(t *testing.T) {
	counting := newCommitScenario(t)
	require.NoError(t, counting.build(t, "first", true))
	counting.plan.writes.Store(0)
	require.NoError(t, counting.build(t, "second", false))
	totalWrites := counting.plan.writes.Load()
	require.Positive(t, totalWrites)

	var preCommit, postCommit int
	for position := int64(1); position <= totalWrites; position++ {
		scenario := newCommitScenario(t)
		require.NoError(t, scenario.build(t, "first", true))
		distBefore := scenario.distSnapshot(t)
		registryBefore := scenario.registry.snapshot()

		scenario.plan.writes.Store(0)
		scenario.plan.failAt = position
		err := scenario.build(t, "second", false)
		require.ErrorIs(t, err, errInjectedFault, "write position %d", position)

		distAfter := scenario.distSnapshot(t)
		if len(differingKeys(distBefore, distAfter)) > 0 {
			postCommit++
			for _, file := range slices.Concat(scenario.lastStaged.Files, scenario.lastStaged.ArtefactFiles, []generator_domain.StagedFile{scenario.lastManifest}) {
				relative := filepath.FromSlash(file.Path[len("dist/"):])
				assert.Equal(t, string(file.Content), distAfter[relative], "%v: committed %s", scenario.plan.failure, file.Path)
			}
			continue
		}
		preCommit++
		assert.Empty(t, differingKeys(registryBefore, scenario.registry.snapshot()), "%v: the registry stays byte-identical", scenario.plan.failure)
	}
	assert.Positive(t, preCommit)
	assert.Positive(t, postCommit)
	t.Logf("%d write positions: %d before the commit point left everything byte-identical, %d after it committed every staged file", totalWrites, preCommit, postCommit)
}

func TestGenerationCommit_ASuccessfulBuildPublishesEverythingAndLeavesNoCopies(t *testing.T) {
	scenario := newCommitScenario(t)
	require.NoError(t, scenario.build(t, "first", true))
	require.NoError(t, scenario.build(t, "second", false))

	dist := scenario.distSnapshot(t)
	for filePath := range dist {
		assert.NotContains(t, filePath, ".piko-gen-", "no staged or backup copy is left behind")
	}
	assert.NotContains(t, dist, filepath.Join("pages", "pages_about_1a2b3c4d")+"/", "the orphaned page directory is removed")
	assert.Contains(t, dist, "i18n.bin")
	assert.Contains(t, dist[filepath.Join("ts", "actions.gen.ts")], "'user.second'")
	registry := scenario.registry.snapshot()
	assert.Contains(t, registry["pk-js/pages/index.js"], "second")
	assert.Contains(t, registry["pk-js/pk/actions.gen.js"], `"user.second"`)
	assert.Equal(t, "2 components", registry["sitemap.xml"])
}

func withoutCommitBookkeeping(snapshot map[string]string) map[string]string {
	kept := make(map[string]string, len(snapshot))
	for name, content := range snapshot {
		if !strings.HasPrefix(filepath.Base(name), ".piko-") {
			kept[name] = content
		}
	}
	return kept
}

func TestGenerationCommit_AnInterruptedCommitOnDiskIsRolledBackByTheNextOne(t *testing.T) {
	dryRun := newCommitScenario(t)
	require.NoError(t, dryRun.build(t, "first", true))
	dryRun.plan.writes.Store(0)
	dryRun.plan.log = nil
	require.NoError(t, dryRun.build(t, "second", false))
	manifestReplaced := int64(slices.Index(dryRun.plan.log, "rename "+filepath.Join("dist", "manifest.bin"))) + 1
	require.Positive(t, manifestReplaced)

	scenario := newCommitScenario(t)
	require.NoError(t, scenario.build(t, "first", true))
	before := withoutCommitBookkeeping(scenario.distSnapshot(t))
	scenario.plan.writes.Store(0)
	scenario.plan.crashAt = manifestReplaced
	require.ErrorIs(t, scenario.build(t, "second", false), errInjectedFault)
	require.NotEmpty(t, differingKeys(before, withoutCommitBookkeeping(scenario.distSnapshot(t))), "the crash left a mixed dist")
	require.FileExists(t, filepath.Join(scenario.baseDir, "dist", ".piko-commit.journal"))

	scenario.plan.crashAt = 0
	files, err := NewSandboxGenerationFileStore(scenario.sandbox(t, scenario.baseDir))
	require.NoError(t, err)
	scripts, err := NewPKJSEmitter(scenario.registry.service())
	require.NoError(t, err)
	restarted, err := generator_domain.NewGenerationCommitter(generator_domain.GenerationCommitPorts{
		Files: files, Scripts: scripts, SEO: generator_domain.DisabledSEOService(),
	})
	require.NoError(t, err)
	manifest := generator_domain.StagedFile{Path: "dist/manifest.bin", Content: []byte(before["manifest.bin"])}
	require.NoError(t, restarted.Commit(t.Context(), &generator_domain.StagedGeneration{Generation: 1000}, manifest))

	assert.Empty(t, differingKeys(before, withoutCommitBookkeeping(scenario.distSnapshot(t))),
		"the next commit rolled the interrupted one back before committing")
	assert.NoFileExists(t, filepath.Join(scenario.baseDir, "dist", ".piko-commit.journal"))
}

func TestHoldsGeneratedMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		mode     fs.FileMode
		reported bool
		want     bool
	}{
		{name: "the generated mode holds", mode: generator_domain.FilePermission, reported: true, want: true},
		{name: "another mode needs a rewrite where modes are reported", mode: 0o600, reported: true, want: false},
		{name: "another mode is ignored where modes are not reported", mode: 0o666, reported: false, want: true},
		{name: "a directory never holds a file", mode: fs.ModeDir | generator_domain.FilePermission, reported: false, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, holdsGeneratedMode(tt.mode, tt.reported))
		})
	}
}

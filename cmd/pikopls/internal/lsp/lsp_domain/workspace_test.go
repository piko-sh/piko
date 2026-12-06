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

package lsp_domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

type cancellingProjectBuilder struct {
	cancel context.CancelCauseFunc
	cause  error
}

func (b *cancellingProjectBuilder) BuildEditorAnalysis(context.Context, coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	b.cancel(b.cause)
	return nil, errors.New("reading component sources failed")
}

func createTestWorkspace() *workspace {
	docCache := NewDocumentCache()
	return newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.docCache = docCache
		testWorkspace.client = &mockClient{}
	})
}

func TestWorkspace_GetDocument_NotFound(t *testing.T) {
	ws := createTestWorkspace()

	document, exists := ws.GetDocument("file:///nonexistent.pk")

	if exists {
		t.Error("expected exists=false for nonexistent document")
	}
	if document != nil {
		t.Error("expected nil document for nonexistent URI")
	}
}

func TestWorkspace_GetDocument_Found(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	expectedDoc := &document{
		URI:     uri,
		Content: []byte("<template>test</template>"),
	}
	ws.documents[uri] = expectedDoc

	document, exists := ws.GetDocument(uri)

	if !exists {
		t.Error("expected exists=true for existing document")
	}
	if document != expectedDoc {
		t.Error("expected to get the same document pointer")
	}
}

func TestWorkspace_UpdateDocument_New(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	content := []byte("<template>new</template>")

	ws.UpdateDocument(uri, content, 1)

	document, exists := ws.documents[uri]
	if !exists {
		t.Fatal("expected document to be created")
	}
	if !document.dirty {
		t.Error("expected new document to be marked dirty")
	}

	cachedContent, found := ws.docCache.Get(uri)
	if !found {
		t.Error("expected content in docCache")
	}
	if string(cachedContent) != string(content) {
		t.Errorf("expected cached content %q, got %q", content, cachedContent)
	}
}

func TestWorkspace_UpdateDocument_Existing(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	existingDoc := &document{
		URI:     uri,
		Content: []byte("<template>old</template>"),
		dirty:   false,
	}
	ws.documents[uri] = existingDoc

	newContent := []byte("<template>updated</template>")
	ws.UpdateDocument(uri, newContent, 2)

	if !existingDoc.dirty {
		t.Error("expected existing document to be marked dirty after update")
	}

	cachedContent, _ := ws.docCache.Get(uri)
	if string(cachedContent) != string(newContent) {
		t.Errorf("expected cached content %q, got %q", newContent, cachedContent)
	}
}

func TestWorkspace_ConcurrentUpdateDocument(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	const goroutines = 50
	const iterations = 100

	var wg sync.WaitGroup

	for id := range goroutines {
		wg.Go(func() {
			for j := range iterations {
				content := fmt.Appendf(nil, "<template>content-%d-%d</template>", id, j)
				ws.UpdateDocument(uri, content, 1)
			}
		})
	}

	wg.Wait()

	document, exists := ws.GetDocument(uri)
	if !exists {
		t.Fatal("expected document to exist after concurrent updates")
	}
	if !document.dirty {
		t.Error("expected document to be dirty after updates")
	}
}

func TestWorkspace_ConcurrentGetDocument(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ws.documents[uri] = &document{
		URI:     uri,
		Content: []byte("<template>test</template>"),
	}

	const goroutines = 100
	const iterations = 500

	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				_, _ = ws.GetDocument(uri)
			}
		})
	}

	wg.Wait()
}

func TestWorkspace_ConcurrentUpdateAndGet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	const goroutines = 50
	const iterations = 100

	var wg sync.WaitGroup

	for id := range goroutines {
		wg.Go(func() {
			for j := range iterations {
				content := fmt.Appendf(nil, "<template>content-%d-%d</template>", id, j)
				ws.UpdateDocument(uri, content, 1)
			}
		})
	}

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				_, _ = ws.GetDocument(uri)
			}
		})
	}

	wg.Wait()
}

func TestWorkspace_SetupAnalysisContext_CancelsPrevious(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	_, doneChan1, _ := ws.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})

	ws.mu.RLock()
	_, hasCancel := ws.cancelFuncs[uri]
	_, hasDone := ws.analysisDone[uri]
	ws.mu.RUnlock()

	if !hasCancel {
		t.Error("expected cancel function to be registered")
	}
	if !hasDone {
		t.Error("expected done channel to be registered")
	}

	_, doneChan2, _ := ws.setupAnalysisContext(ctx, uri, analysisRequest{generation: 2})

	select {
	case <-doneChan1:

	default:
		t.Error("expected first done channel to be closed when setting up new analysis")
	}

	select {
	case <-doneChan2:
		t.Error("expected second done channel to still be open")
	default:

	}
}

func TestWorkspace_CleanupAnalysisContext_SignalsCompletion(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ctx := t.Context()

	_, doneChan, token := ws.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})

	ws.cleanupAnalysisContext(ctx, uri, doneChan, token)

	select {
	case <-doneChan:

	default:
		t.Error("expected done channel to be closed after cleanup")
	}

	ws.mu.RLock()
	_, hasCancel := ws.cancelFuncs[uri]
	_, hasDone := ws.analysisDone[uri]
	ws.mu.RUnlock()

	if hasCancel {
		t.Error("expected cancel function to be removed after cleanup")
	}
	if hasDone {
		t.Error("expected done channel to be removed after cleanup")
	}
}

func TestWorkspace_ConcurrentSetupCleanup(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	ws := createTestWorkspace()
	const goroutines = 20
	const iterations = 50

	var wg sync.WaitGroup

	for id := range goroutines {
		wg.Go(func() {
			uri := protocol.DocumentURI(fmt.Sprintf("file:///test%d.pk", id))
			ctx := t.Context()

			for range iterations {
				_, doneChan, token := ws.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})

				ws.cleanupAnalysisContext(ctx, uri, doneChan, token)
			}
		})
	}

	wg.Wait()
}

func TestWorkspace_ConcurrentSetupCleanup_SameURI(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	const goroutines = 20
	const iterations = 50

	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			ctx := t.Context()

			for range iterations {
				_, doneChan, token := ws.setupAnalysisContext(ctx, uri, analysisRequest{generation: 1})
				ws.cleanupAnalysisContext(ctx, uri, doneChan, token)
			}
		})
	}

	wg.Wait()
}

func TestWorkspace_GetCachedCleanDocument_Dirty(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	ws.documents[uri] = &document{
		URI:   uri,
		dirty: true,
	}

	document := ws.getCachedCleanDocument(t.Context(), uri)

	if document != nil {
		t.Error("expected nil for dirty document")
	}
}

func TestWorkspace_GetCachedCleanDocument_Clean(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	expectedDoc := &document{
		URI:   uri,
		dirty: false,
	}
	ws.documents[uri] = expectedDoc

	document := ws.getCachedCleanDocument(t.Context(), uri)

	if document != expectedDoc {
		t.Error("expected to get the cached clean document")
	}
}

func TestWorkspace_GetCachedCleanDocument_NotFound(t *testing.T) {
	ws := createTestWorkspace()

	document := ws.getCachedCleanDocument(t.Context(), "file:///nonexistent.pk")

	if document != nil {
		t.Error("expected nil for nonexistent document")
	}
}

func TestNewWorkspace_InitialisesMaps(t *testing.T) {
	dependencies := workspaceDependencies{
		Client:   &mockClient{},
		DocCache: NewDocumentCache(),
	}
	rootURI := protocol.DocumentURI("file:///project")

	ws := newWorkspace(dependencies, rootURI)

	if ws == nil {
		t.Fatal("expected non-nil workspace")
	}
	if ws.documents == nil {
		t.Error("expected documents map to be initialised")
	}
	if ws.actionProviders == nil {
		t.Error("expected actionProviders map to be initialised")
	}
	if ws.cancelFuncs == nil {
		t.Error("expected cancelFuncs map to be initialised")
	}
	if ws.analysisDone == nil {
		t.Error("expected analysisDone map to be initialised")
	}
	if ws.rootURI != rootURI {
		t.Errorf("rootURI = %q, want %q", ws.rootURI, rootURI)
	}
	if ws.client != dependencies.Client {
		t.Error("expected client to be set from deps")
	}
	if ws.docCache != dependencies.DocCache {
		t.Error("expected docCache to be set from deps")
	}
}

func TestSetConn_UpdatesConnection(t *testing.T) {
	ws := createTestWorkspace()

	if ws.conn != nil {
		t.Error("expected initial conn to be nil")
	}

	ws.setConn(nil)

	conn := ws.getConn()
	if conn != nil {
		t.Error("expected conn to remain nil after setting nil")
	}
}

func TestRemoveDocument_RemovesFromAllMaps(t *testing.T) {
	ws := createTestWorkspace()
	testURI := protocol.DocumentURI("file:///test.pk")
	ws.documents[testURI] = &document{URI: testURI}
	ws.docCache.Set(testURI, []byte("content"))

	ws.RemoveDocument(t.Context(), testURI)

	if _, exists := ws.documents[testURI]; exists {
		t.Error("expected document to be removed from documents map")
	}
	if _, found := ws.docCache.Get(testURI); found {
		t.Error("expected document to be removed from docCache")
	}
}

func TestRemoveDocument_CancelsInFlightAnalysis(t *testing.T) {
	ws := createTestWorkspace()
	testURI := protocol.DocumentURI("file:///test.pk")
	ws.documents[testURI] = &document{URI: testURI}

	cancelled := false
	ws.cancelFuncs[testURI] = func(error) { cancelled = true }
	doneChan := make(chan struct{})
	ws.analysisDone[testURI] = doneChan

	ws.RemoveDocument(t.Context(), testURI)

	if !cancelled {
		t.Error("expected cancel function to be called")
	}
	if _, exists := ws.cancelFuncs[testURI]; exists {
		t.Error("expected cancelFunc to be removed")
	}
	if _, exists := ws.analysisDone[testURI]; exists {
		t.Error("expected analysisDone to be removed")
	}
}

func TestRemoveDocument_PublishesClearDiagnostics(t *testing.T) {
	published := make(chan *protocol.PublishDiagnosticsParams, 1)
	client := &mockClient{
		PublishDiagnosticsFunc: func(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
			published <- params
			return nil
		},
	}

	ws := createTestWorkspace()
	ws.client = client
	testURI := protocol.DocumentURI("file:///test.pk")
	ws.documents[testURI] = &document{URI: testURI}
	ws.docCache.Set(testURI, []byte("content"))

	ws.RemoveDocument(t.Context(), testURI)

	select {
	case params := <-published:
		if params.URI != testURI {
			t.Errorf("published URI = %q, want %q", params.URI, testURI)
		}
		if len(params.Diagnostics) != 0 {
			t.Errorf("expected empty diagnostics, got %d", len(params.Diagnostics))
		}
	case <-time.After(2 * time.Second):
		t.Error("timed out waiting for diagnostics to be published")
	}
}

func TestRemoveDocument_NilClient_DoesNotPanic(t *testing.T) {
	ws := createTestWorkspace()
	ws.client = nil
	testURI := protocol.DocumentURI("file:///test.pk")
	ws.documents[testURI] = &document{URI: testURI}

	ws.RemoveDocument(t.Context(), testURI)
}

func TestCopyActionProviders_ReturnsShallowCopy(t *testing.T) {
	ws := createTestWorkspace()
	ws.actionProviders = make(map[string]annotator_domain.ActionInfoProvider)
	ws.actionProviders["test"] = nil

	copied := ws.copyActionProviders()

	if len(copied) != 1 {
		t.Errorf("expected 1 provider, got %d", len(copied))
	}

	copied["new"] = nil
	if len(ws.actionProviders) != 1 {
		t.Error("modifying copy should not affect original")
	}
}

func TestCopyActionProviders_EmptyMap(t *testing.T) {
	ws := createTestWorkspace()
	ws.actionProviders = make(map[string]annotator_domain.ActionInfoProvider)

	copied := ws.copyActionProviders()

	if copied == nil {
		t.Fatal("expected non-nil map")
	}
	if len(copied) != 0 {
		t.Errorf("expected empty map, got %d entries", len(copied))
	}
}

func TestHandleNilProjectResult(t *testing.T) {
	const testURI = protocol.DocumentURI("file:///project/pages/test.pk")
	testCases := []struct {
		analysisErr   error
		name          string
		wantMessage   string
		wantErr       error
		requested     uint64
		wantCommitted bool
	}{
		{
			name:          "a failed analysis commits a fallback document and shows the failure",
			analysisErr:   errors.New("type check broke"),
			requested:     3,
			wantCommitted: true,
			wantMessage:   "Analysis failed: type check broke",
		},
		{
			name:          "an analysis with no result and no error shows that it produced nothing",
			requested:     3,
			wantCommitted: true,
			wantMessage:   "Analysis completed but produced no result",
		},
		{
			name:        "a cancelled analysis commits nothing and shows nothing",
			analysisErr: fmt.Errorf("hashing build inputs: %w", errAnalysisSuperseded),
			requested:   3,
			wantErr:     errAnalysisSuperseded,
		},
		{
			name:        "a failure of a superseded generation is never shown",
			analysisErr: errors.New("type check broke"),
			requested:   4,
			wantErr:     errAnalysisSuperseded,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := newPublishRecorder()
			ws := createTestWorkspace()
			ws.client = recorder.client()
			ws.docCache.Set(testURI, []byte("<template>content</template>"))
			ws.requestedGeneration[testURI] = testCase.requested
			moduleCtx := &ModuleContext{Resolver: &resolver_domain.MockResolver{}}

			result, err := ws.handleNilProjectResult(t.Context(), testURI, moduleCtx, testCase.analysisErr, analysisOwner{token: 1, gen: 3})
			ws.goroutineWG.Wait()

			stored, committed := ws.GetDocument(testURI)
			assert.Equal(t, testCase.wantCommitted, committed)
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, result)
				assert.Empty(t, recorder.published, "nothing is published for a cancelled or superseded analysis")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, result)
			assert.Same(t, result, stored)
			assert.Equal(t, "<template>content</template>", string(result.Content))
			assert.False(t, result.dirty)
			require.Len(t, recorder.published, 1)
			published := <-recorder.published
			require.Len(t, published.Diagnostics, 1)
			assert.Equal(t, testCase.wantMessage, published.Diagnostics[0].Message)
		})
	}
}

func TestPrepareAnalysisInputs_ACancelledDiscoveryPublishesNothing(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pages"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.27\n"), 0o600))
	pagePath := filepath.Join(root, "pages", "index.pk")
	require.NoError(t, os.WriteFile(pagePath, []byte("<template></template>"), 0o600))
	recorder := newPublishRecorder()
	ws := createTestWorkspace()
	ws.client = recorder.client()
	ws.moduleManager = NewModuleContextManager(&config.PathsConfig{PagesSourceDir: new("pages")}, root, nil)
	_, err := ws.moduleManager.GetContextForFile(t.Context(), pagePath)
	require.NoError(t, err)
	analysisCtx, cancel := context.WithCancelCause(t.Context())
	cancel(errAnalysisSuperseded)

	_, _, err = ws.prepareAnalysisInputs(analysisCtx, documentURIForPath(pagePath), analysisOwner{token: 1, gen: 1})
	ws.goroutineWG.Wait()

	require.ErrorIs(t, err, errAnalysisSuperseded, "the error is the cancellation's cause")
	assert.Empty(t, recorder.published, "a cancelled discovery is not shown to the user as a failure")
}

func TestRunScopedAnalysis_ASupersededBuildReturnsItsCause(t *testing.T) {
	ws := createTestWorkspace()
	analysisCtx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	ws.coordinator = &cancellingProjectBuilder{cancel: cancel, cause: errAnalysisSuperseded}
	ws.requestedGeneration[editTestURI] = 1
	moduleCtx := &ModuleContext{
		ModuleRoot: "/project",
		ModuleName: "example.com/app",
		Resolver:   &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/project" }},
	}
	entryPoints := []annotator_dto.EntryPoint{{Path: "example.com/app/pages/typing.pk", IsPage: true}}

	result, err := ws.runScopedAnalysis(t.Context(), analysisCtx, editTestURI, moduleCtx, entryPoints, 1, 1)
	ws.goroutineWG.Wait()

	assert.Nil(t, result)
	require.ErrorIs(t, err, errAnalysisSuperseded, "the caller learns why the build stopped, not only that it did")
}

func TestLogComponentStatus_MissingComponent_DoesNotPanic(t *testing.T) {
	ws := createTestWorkspace()
	testURI := protocol.DocumentURI("file:///test.pk")

	ws.logComponentStatus(t.Context(), testURI, "/test/file.pk", &annotator_dto.EditorAnalysis{}, nil)
}

func TestLogComponentStatus_WithComponent_DoesNotPanic(t *testing.T) {
	ws := createTestWorkspace()
	testURI := protocol.DocumentURI("file:///test.pk")
	component := &annotator_dto.EditorComponent{
		Annotation: &annotator_dto.AnnotationResult{AnnotatedAST: newTestAnnotatedAST()},
		SourcePath: "/test/file.pk",
		HashedName: "file_abc123",
	}

	ws.logComponentStatus(t.Context(), testURI, "/test/file.pk", &annotator_dto.EditorAnalysis{}, component)
}

func TestEditorAnalysisComponentForPath(t *testing.T) {
	graphWith := func(paths map[string]string) *annotator_dto.VirtualModule {
		hashes := make(map[string]string, len(paths))
		for path, hash := range paths {
			hashes[hash] = path
		}
		return &annotator_dto.VirtualModule{Graph: &annotator_dto.ComponentGraph{PathToHashedName: paths, HashedNameToPath: hashes}}
	}
	testCases := []struct {
		name    string
		project *annotator_dto.ProjectAnnotationResult
		absPath string
		wantNil bool
	}{
		{
			name:    "nil VirtualModule returns nil",
			project: &annotator_dto.ProjectAnnotationResult{},
			absPath: "/test.pk",
			wantNil: true,
		},
		{
			name:    "nil Graph returns nil",
			project: &annotator_dto.ProjectAnnotationResult{VirtualModule: &annotator_dto.VirtualModule{}},
			absPath: "/test.pk",
			wantNil: true,
		},
		{
			name: "path not in the graph returns nil",
			project: &annotator_dto.ProjectAnnotationResult{
				VirtualModule:    graphWith(map[string]string{"/other.pk": "other_abc"}),
				ComponentResults: map[string]*annotator_dto.AnnotationResult{"other_abc": {}},
			},
			absPath: "/test.pk",
			wantNil: true,
		},
		{
			name: "hashed name not in ComponentResults returns nil",
			project: &annotator_dto.ProjectAnnotationResult{
				VirtualModule:    graphWith(map[string]string{"/test.pk": "test_abc"}),
				ComponentResults: map[string]*annotator_dto.AnnotationResult{},
			},
			absPath: "/test.pk",
			wantNil: true,
		},
		{
			name: "valid path and result returns the component",
			project: &annotator_dto.ProjectAnnotationResult{
				VirtualModule: graphWith(map[string]string{"/test.pk": "test_abc"}),
				ComponentResults: map[string]*annotator_dto.AnnotationResult{
					"test_abc": {AnnotatedAST: newTestAnnotatedAST()},
				},
			},
			absPath: "/test.pk",
			wantNil: false,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			component := testModuleSnapshot(tc.project).Load().Component(tc.absPath)

			if tc.wantNil {
				assert.Nil(t, component)
				return
			}
			require.NotNil(t, component)
			assert.Equal(t, "test_abc", component.HashedName)
			assert.Same(t, tc.project.ComponentResults["test_abc"], component.Annotation)
		})
	}
}

func TestDocumentDiagnostics(t *testing.T) {
	const testURI = protocol.DocumentURI("file:///test.pk")
	testCases := []struct {
		document *document
		name     string
	}{
		{
			name:     "a document without a module snapshot clears the diagnostics",
			document: &document{URI: testURI},
		},
		{
			name: "a document with a clean analysis publishes an empty list",
			document: &document{URI: testURI, module: testModuleSnapshot(&annotator_dto.ProjectAnnotationResult{
				AllDiagnostics: []*ast_domain.Diagnostic{},
			})},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ws := createTestWorkspace()

			diagnostics := ws.documentDiagnostics(testURI, testCase.document)(t.Context())

			assert.NotNil(t, diagnostics, "an empty list clears the client's diagnostics")
			assert.Empty(t, diagnostics)
		})
	}
}

func TestSendDiagnostics(t *testing.T) {
	refused := errors.New("publish failed")
	testCases := []struct {
		client  protocol.Client
		wantErr error
		name    string
	}{
		{name: "a missing client is skipped"},
		{
			name: "a client failure is returned",
			client: &mockClient{PublishDiagnosticsFunc: func(context.Context, *protocol.PublishDiagnosticsParams) error {
				return refused
			}},
			wantErr: refused,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ws := createTestWorkspace()
			ws.client = testCase.client

			err := ws.sendDiagnostics(t.Context(), &protocol.PublishDiagnosticsParams{URI: "file:///test.pk"})

			if testCase.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, testCase.wantErr)
		})
	}
}

type testDirEntry struct {
	name  string
	isDir bool
}

func (e *testDirEntry) Name() string               { return e.name }
func (e *testDirEntry) IsDir() bool                { return e.isDir }
func (e *testDirEntry) Type() fs.FileMode          { return 0 }
func (e *testDirEntry) Info() (fs.FileInfo, error) { return nil, nil }

func TestCreateDocumentFromAnalysis(t *testing.T) {
	ws := createTestWorkspace()
	testURI := protocol.DocumentURI("file:///test.pk")
	ws.docCache.Set(testURI, []byte("<template>test</template>"))

	moduleCtx := &ModuleContext{
		Resolver: &resolver_domain.MockResolver{},
	}

	module := testModuleSnapshot(&annotator_dto.ProjectAnnotationResult{
		VirtualModule: &annotator_dto.VirtualModule{
			Graph: &annotator_dto.ComponentGraph{
				PathToHashedName: map[string]string{},
			},
		},
		ComponentResults: map[string]*annotator_dto.AnnotationResult{},
	})

	document := ws.createDocumentFromAnalysis(t.Context(), testURI, module.Load(), module, moduleCtx)

	if document == nil {
		t.Fatal("expected non-nil document")
	}
	if document.URI != testURI {
		t.Errorf("URI = %q, want %q", document.URI, testURI)
	}
	if string(document.Content) != "<template>test</template>" {
		t.Errorf("Content = %q, want cached content", document.Content)
	}
	if document.dirty {
		t.Error("expected document to be clean")
	}
	if document.snapshot() != module.Load() {
		t.Error("expected the document to refer to the module snapshot")
	}
	if document.Resolver != moduleCtx.Resolver {
		t.Error("expected Resolver to be set from moduleCtx")
	}
}

func TestWorkspace_ConcurrentSetConnGetConn(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	ws := createTestWorkspace()
	const goroutines = 50
	const iterations = 100

	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				ws.setConn(nil)
			}
		})
	}

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				_ = ws.getConn()
			}
		})
	}

	wg.Wait()
}

func TestFailureDiagnostics(t *testing.T) {
	diagnostics := failureDiagnostics("test error message")(t.Context())

	require.Len(t, diagnostics, 1)
	assert.Equal(t, "test error message", diagnostics[0].Message)
	assert.Equal(t, protocol.DiagnosticSeverityError, diagnostics[0].Severity)
	assert.Equal(t, "pikopls", diagnostics[0].Source)
}

func TestWorkspace_Close_DrainsAllGoroutines(t *testing.T) {
	t.Parallel()

	ws := createTestWorkspace()

	const goroutines = 10
	finished := make(chan struct{}, goroutines)
	for range goroutines {
		ws.spawnTracked(t.Context(), "lsp.workspace.test", func() {
			time.Sleep(20 * time.Millisecond)
			finished <- struct{}{}
		})
	}

	if err := ws.Close(t.Context()); err != nil {
		t.Fatalf("Close returned an error: %v", err)
	}

	if got := len(finished); got != goroutines {
		t.Fatalf("expected %d goroutines to finish before Close returned, got %d", goroutines, got)
	}
}

func TestWorkspace_Close_RecoversFromPanic(t *testing.T) {
	t.Parallel()

	ws := createTestWorkspace()

	ws.spawnTracked(t.Context(), "lsp.workspace.test.panic", func() {
		panic("simulated workspace panic")
	})

	if err := ws.Close(t.Context()); err != nil {
		t.Fatalf("Close returned an error: %v", err)
	}
}

func TestWorkspace_Close_NilSafe(t *testing.T) {
	t.Parallel()

	var ws *workspace
	if err := ws.Close(t.Context()); err != nil {
		t.Fatalf("Close on nil workspace returned an error: %v", err)
	}
}

func TestPublishComponentDiagnosticsAcrossRepair(t *testing.T) {
	workspace := createTestWorkspace()
	const componentURI = protocol.DocumentURI("file:///components/status-field.pkc")
	for _, withProject := range []bool{false, true} {
		for _, member := range []string{"missing", "count"} {
			component := &document{URI: componentURI, Content: []byte(`<template name="status-field"><output>{{ state.` + member + ` }}</output></template>
<script lang="ts">const state={count:1};</script>`)}
			if withProject {
				component.module = testModuleSnapshot(&annotator_dto.ProjectAnnotationResult{})
			}

			diagnostics := workspace.documentDiagnostics(componentURI, component)(t.Context())

			if member == "missing" {
				require.Len(t, diagnostics, 1, "project result %t", withProject)
				assert.Equal(t, "Unknown state property 'missing'", diagnostics[0].Message)
			} else {
				assert.Empty(t, diagnostics, "project result %t", withProject)
				assert.NotNil(t, diagnostics, "an empty list clears the client's diagnostics")
			}
		}
	}
}

func TestPublishDiagnosticsDropsStaleGoplsDiagnosticsWithoutAProject(t *testing.T) {
	workspace := createTestWorkspace()
	const pageURI = protocol.DocumentURI("file:///pages/index.pk")
	workspace.goplsDiagnostics = map[protocol.DocumentURI][]protocol.Diagnostic{pageURI: {{Message: "stale gopls error"}}}

	diagnostics := workspace.documentDiagnostics(pageURI, &document{URI: pageURI, Content: []byte("<template><p>x</p></template>")})(t.Context())

	assert.Empty(t, diagnostics, "gopls diagnostics from an earlier analysis must not be republished")
}

func TestMergeDiagnosticsDropsRepeats(t *testing.T) {
	first := protocol.Diagnostic{Message: "Unknown state property 'missing'", Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 2}}}
	other := protocol.Diagnostic{Message: "Unknown state property 'missing'", Range: protocol.Range{Start: protocol.Position{Line: 3, Character: 2}}}

	merged := mergeDiagnostics([]protocol.Diagnostic{first}, []protocol.Diagnostic{first, other}, nil)

	assert.Equal(t, []protocol.Diagnostic{first, other}, merged)
	assert.NotNil(t, mergeDiagnostics(), "no diagnostics is an empty, not nil, list")
}

func TestGetTypeQuerier_ResultWithoutTypeFacts_ReturnsNil(t *testing.T) {
	ws := createTestWorkspace()

	if result := ws.getTypeQuerier(t.Context(), &annotator_dto.EditorAnalysis{}); result != nil {
		t.Error("expected nil without a type facts port")
	}
}

func TestGetDocumentForCompletion(t *testing.T) {
	const uri = protocol.DocumentURI("file:///project/pages/index.pk")
	stopped := errors.New("client cancelled the completion")
	testCases := []struct {
		prepare func(t *testing.T, ws *workspace) context.Context
		wantErr error
		name    string
	}{
		{
			name: "the committed document of the asked generation is returned",
			prepare: func(t *testing.T, ws *workspace) context.Context {
				generation := ws.UpdateDocument(uri, []byte("v1"), 1)
				require.True(t, ws.commitAnalysedDocument(uri, &document{URI: uri}, analysisOwner{token: 1, gen: generation}, noDiagnostics))
				return t.Context()
			},
		},
		{
			name: "an edit that arrives while it waits supersedes the request",
			prepare: func(t *testing.T, ws *workspace) context.Context {
				ws.UpdateDocument(uri, []byte("v1"), 1)
				done := make(chan struct{})
				ws.analysisDone[uri] = done
				return WithOrderingRelease(t.Context(), sync.OnceFunc(func() {
					ws.UpdateDocument(uri, []byte("v2"), 2)
					close(done)
				}))
			},
			wantErr: errAnalysisSuperseded,
		},
		{
			name: "a request cancelled while it waits returns its cause",
			prepare: func(t *testing.T, ws *workspace) context.Context {
				ws.UpdateDocument(uri, []byte("v1"), 1)
				ws.analysisDone[uri] = make(chan struct{})
				ctx, cancel := context.WithCancelCause(t.Context())
				cancel(stopped)
				return ctx
			},
			wantErr: stopped,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ws := createTestWorkspace()
			ctx := testCase.prepare(t, ws)

			result, err := ws.GetDocumentForCompletion(ctx, uri)

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, uri, result.URI)
		})
	}
}

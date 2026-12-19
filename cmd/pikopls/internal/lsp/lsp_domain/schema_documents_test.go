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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/uri"
	"piko.sh/periwinkle"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	schemaTestOrder       = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n}\n"
	schemaTestOrderWider  = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n\tNote string\n}\n"
	schemaTestOrderBroken = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID Missing\n}\n"
)

type schemaTestServer struct {
	server    *Server
	published chan *protocol.PublishDiagnosticsParams
	root      string
}

func newSchemaTestServer(t *testing.T) *schemaTestServer {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.26\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "schemas"), 0o750))

	published := make(chan *protocol.PublishDiagnosticsParams, 32)
	ws := newTestWorkspace(func(w *workspace) {
		w.moduleManager = NewModuleContextManager(&config.PathsConfig{}, root, nil)
		w.client = &mockClient{PublishDiagnosticsFunc: func(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
			published <- params
			return nil
		}}
	})
	server := &Server{
		docCache:  ws.docCache,
		workspace: ws,
		clock:     clock.RealClock(),
		schemas:   newSchemaDocuments(SchemaDocumentLimits{}),
	}
	t.Cleanup(server.backgroundWg.Wait)
	return &schemaTestServer{server: server, published: published, root: root}
}

func (s *schemaTestServer) writeSchema(t *testing.T, relativePath, content string) (string, protocol.DocumentURI) {
	t.Helper()
	full := filepath.Join(s.root, filepath.FromSlash(relativePath))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	return full, uri.File(full)
}

func (s *schemaTestServer) generateAsProject(t *testing.T, options schemagen_dto.Options) {
	t.Helper()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		CWD:               s.root,
		AllowedPaths:      []string{s.root},
		Enabled:           true,
		RequireSingleLink: false,
		NoSymlinks:        false,
	})
	require.NoError(t, err)
	service := schemagen_domain.NewService(factory, &schemagen_domain.Config{
		BaseDirectory:      s.root,
		SchemasDirectory:   "schemas",
		ModuleName:         "example.com/app",
		Options:            options,
		UseRecordedOptions: false,
	})
	report, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.False(t, report.HasErrors(), "%v", report.AllDiagnostics())
}

func (s *schemaTestServer) save(t *testing.T, documentURI protocol.DocumentURI, content string) {
	t.Helper()
	require.NoError(t, s.server.DidSave(t.Context(), &protocol.DidSaveTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: documentURI},
		Text:         content,
	}))
}

func (s *schemaTestServer) next(t *testing.T) *protocol.PublishDiagnosticsParams {
	t.Helper()
	select {
	case params := <-s.published:
		return params
	case <-time.After(10 * time.Second):
		require.FailNow(t, "no diagnostics were published")
		return nil
	}
}

func (s *schemaTestServer) open(t *testing.T, documentURI protocol.DocumentURI, content string) {
	t.Helper()
	require.NoError(t, s.server.DidOpen(t.Context(), &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: documentURI, LanguageID: "periwinkle", Version: 1, Text: content},
	}))
}

func (s *schemaTestServer) waitFor(
	t *testing.T,
	documentURI protocol.DocumentURI,
	accept func(*protocol.PublishDiagnosticsParams) bool,
) *protocol.PublishDiagnosticsParams {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case params := <-s.published:
			if params.URI == documentURI && accept(params) {
				return params
			}
		case <-deadline:
			require.FailNow(t, "the expected diagnostics were not published", "%s", documentURI)
			return nil
		}
	}
}

func (s *schemaTestServer) waitForEach(
	t *testing.T,
	accept func(*protocol.PublishDiagnosticsParams) bool,
	documentURIs ...protocol.DocumentURI,
) map[protocol.DocumentURI]*protocol.PublishDiagnosticsParams {
	t.Helper()
	found := make(map[protocol.DocumentURI]*protocol.PublishDiagnosticsParams, len(documentURIs))
	deadline := time.After(10 * time.Second)
	for len(found) < len(documentURIs) {
		select {
		case params := <-s.published:
			if slices.Contains(documentURIs, params.URI) && accept(params) {
				found[params.URI] = params
			}
		case <-deadline:
			require.FailNow(t, "the expected diagnostics were not published", "%v", documentURIs)
			return nil
		}
	}
	return found
}

func (s *schemaTestServer) change(t *testing.T, documentURI protocol.DocumentURI, version int32, content string) {
	t.Helper()
	require.NoError(t, s.server.DidChange(t.Context(), &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: documentURI}, Version: version},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{{Text: content}},
	}))
}

func cleanDiagnostics(params *protocol.PublishDiagnosticsParams) bool {
	return len(params.Diagnostics) == 0
}

func TestSchemaDocument_OpenPublishesCleanDiagnostics(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)

	fixture.open(t, documentURI, schemaTestOrder)

	params := fixture.next(t)
	assert.Equal(t, documentURI, params.URI)
	assert.Empty(t, params.Diagnostics)
	assert.Equal(t, uint32(1), params.Version)
	assert.Empty(t, fixture.server.workspace.documents, "schema documents never enter template analysis")
}

func TestSchemaDocument_ChangePublishesErrors(t *testing.T) {
	fixture := newSchemaTestServer(t)
	path, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	require.NoError(t, fixture.server.DidChange(t.Context(), &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: documentURI}, Version: 2},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{{Text: schemaTestOrderBroken}},
	}))

	params := fixture.next(t)
	require.NotEmpty(t, params.Diagnostics)
	assert.Equal(t, protocol.DiagnosticSeverityError, params.Diagnostics[0].Severity)
	assert.NotNil(t, params.Diagnostics[0].Code)
	assert.Equal(t, uint32(2), params.Version)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, schemaTestOrder, string(content), "a change is checked without writing")
	assert.NoDirExists(t, filepath.Join(fixture.root, "schemas", "order"))
}

func TestSchemaDocument_SaveRegeneratesThePackage(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.generateAsProject(t, schemagen_dto.Options{EmitTests: new(true)})
	optionsPath := filepath.Join(fixture.root, "schemas", "order", ".piko-schema-options")
	optionsBefore, err := os.ReadFile(optionsPath)
	require.NoError(t, err)
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrderWider)
	fixture.save(t, documentURI, schemaTestOrderWider)

	params := fixture.next(t)
	for _, diagnostic := range params.Diagnostics {
		assert.Equal(t, protocol.DiagnosticSeverityWarning, diagnostic.Severity, diagnostic.Message)
	}
	fixture.server.backgroundWg.Wait()
	generated, err := os.ReadFile(filepath.Join(fixture.root, "schemas", "order", "order_pwk.go"))
	require.NoError(t, err)
	assert.Contains(t, string(generated), "Note", "saving writes the generated Go so gopls sees the types")
	tests, err := filepath.Glob(filepath.Join(fixture.root, "schemas", "order", "*_test.go"))
	require.NoError(t, err)
	assert.NotEmpty(t, tests, "the save keeps the options the project recorded")
	optionsAfter, err := os.ReadFile(optionsPath)
	require.NoError(t, err)
	assert.Equal(t, optionsBefore, optionsAfter, "the language server never changes the options file")
}

func TestSchemaDocument_SaveWithoutRecordedOptionsWritesNothing(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	fixture.save(t, documentURI, schemaTestOrder)

	params := fixture.next(t)
	assert.Empty(t, params.Diagnostics, "the schema is still checked")
	assert.NoDirExists(t, filepath.Join(fixture.root, "schemas", "order"),
		"a package the project has not generated is left alone")
}

func TestSchemaDocument_BreakingChangeIsAWarning(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrderWider)
	fixture.generateAsProject(t, schemagen_dto.Options{})

	fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.open(t, documentURI, schemaTestOrder)

	params := fixture.next(t)
	require.NotEmpty(t, params.Diagnostics)
	for _, diagnostic := range params.Diagnostics {
		assert.Equal(t, protocol.DiagnosticSeverityWarning, diagnostic.Severity, diagnostic.Message)
	}

	require.NoError(t, fixture.server.DidSave(t.Context(), &protocol.DidSaveTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: documentURI},
		Text:         schemaTestOrder,
	}))
	saved := fixture.next(t)
	assert.NotEmpty(t, saved.Diagnostics, "the warning stays after the save")
}

func TestSchemaDocument_ClosePublishesNoDiagnostics(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrderBroken)
	fixture.open(t, documentURI, schemaTestOrderBroken)
	require.NotEmpty(t, fixture.next(t).Diagnostics)

	require.NoError(t, fixture.server.DidClose(t.Context(), &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: documentURI},
	}))

	params := fixture.next(t)
	assert.Empty(t, params.Diagnostics)
	assert.Empty(t, fixture.server.schemas.openURIs())
}

func TestSchemaDocument_OutsideTheSchemasDirectoryHasNoDiagnostics(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "elsewhere/order.pwk", schemaTestOrderBroken)

	fixture.open(t, documentURI, schemaTestOrderBroken)

	assert.Empty(t, fixture.next(t).Diagnostics)
}

func TestSchemaDocument_WatchedChangeChecksOpenDocumentsAgain(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	require.NoError(t, fixture.server.DidChangeWatchedFiles(t.Context(), &protocol.DidChangeWatchedFilesParams{
		Changes: []*protocol.FileEvent{{URI: uri.File(filepath.Join(fixture.root, "schemas", ".periwinkle-snapshot.pwk")), Type: protocol.FileChangeTypeChanged}},
	}))

	params := fixture.next(t)
	assert.Equal(t, documentURI, params.URI)
}

func TestSchemaDocument_SaveOfAClosedDocumentWithoutTextIsIgnored(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)

	require.NoError(t, fixture.server.DidSave(t.Context(), &protocol.DidSaveTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: documentURI},
	}))
	fixture.server.backgroundWg.Wait()

	assert.Empty(t, fixture.published)
	assert.Empty(t, fixture.server.schemas.openURIs())
}

func TestIsSchemaDocument(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name        string
		documentURI protocol.DocumentURI
		want        bool
	}{
		{name: "schema file", documentURI: uri.File("/project/schemas/order.pwk"), want: true},
		{name: "snapshot", documentURI: uri.File("/project/schemas/order/.periwinkle-snapshot.pwk"), want: false},
		{name: "template", documentURI: uri.File("/project/pages/index.pk"), want: false},
		{name: "unsaved document", documentURI: protocol.DocumentURI("untitled:order.pwk"), want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, IsSchemaDocument(testCase.documentURI))
		})
	}
}

func TestSchemaDocument_SaveFollowedByWatchedChangeStillRegenerates(t *testing.T) {
	fixture := newSchemaTestServer(t)
	fullPath, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.generateAsProject(t, schemagen_dto.Options{})
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	for range DefaultMaxConcurrentSchemaChecks {
		fixture.server.schemas.checks <- struct{}{}
	}

	fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrderWider)
	fixture.save(t, documentURI, schemaTestOrderWider)
	require.NoError(t, fixture.server.DidChangeWatchedFiles(t.Context(), &protocol.DidChangeWatchedFilesParams{
		Changes: []*protocol.FileEvent{{URI: uri.File(fullPath), Type: protocol.FileChangeTypeChanged}},
	}))

	for range DefaultMaxConcurrentSchemaChecks {
		<-fixture.server.schemas.checks
	}

	params := fixture.next(t)
	assert.Equal(t, documentURI, params.URI)
	fixture.server.backgroundWg.Wait()

	generated, err := os.ReadFile(filepath.Join(fixture.root, "schemas", "order", "order_pwk.go"))
	require.NoError(t, err)
	assert.Contains(t, string(generated), "Note", "watched-file revalidation must not cancel save regeneration")
}

func TestSchemaDocument_DiagnosticsPublishBeforeRegenerationCompletes(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)
	fixture.generateAsProject(t, schemagen_dto.Options{})
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	fixture.server.schemas.regenerations <- struct{}{}

	fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrderWider)
	fixture.save(t, documentURI, schemaTestOrderWider)

	params := fixture.next(t)
	assert.Equal(t, documentURI, params.URI)

	<-fixture.server.schemas.regenerations
	fixture.server.backgroundWg.Wait()

	generated, err := os.ReadFile(filepath.Join(fixture.root, "schemas", "order", "order_pwk.go"))
	require.NoError(t, err)
	assert.Contains(t, string(generated), "Note")
}

func TestSchemaDocument_ServerPublishesLimitDiagnosticAndClearsOnClose(t *testing.T) {
	fixture := newSchemaTestServer(t)
	fixture.server.schemas.maxDocumentBytes = 16
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)

	fixture.open(t, documentURI, schemaTestOrder)

	params := fixture.next(t)
	require.Len(t, params.Diagnostics, 1)
	assert.Equal(t, schemagen_dto.CodeLimitExceeded, params.Diagnostics[0].Code)
	assert.Empty(t, fixture.server.schemas.openURIs())

	fixture.server.schemas.maxDocumentBytes = DefaultMaxSchemaDocumentBytes
	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)
	require.Len(t, fixture.server.schemas.openURIs(), 1)

	require.NoError(t, fixture.server.Close(t.Context()))
	assert.Empty(t, fixture.server.schemas.openURIs())
}

func TestSchemaDiagnosticsForDocument(t *testing.T) {
	t.Parallel()
	path := filepath.Join(string(filepath.Separator), "project", "schemas", "invoice", "v2_invoice.pwk")
	sibling := filepath.Join(string(filepath.Separator), "project", "schemas", "invoice", "v1_invoice.pwk")
	directory := filepath.Join(string(filepath.Separator), "project", "schemas", "invoice")

	converted := schemaDiagnosticsForDocument([]schemagen_dto.Diagnostic{
		{Code: "P050", Message: "unknown type", File: path, Line: 4, Column: 3, Severity: schemagen_dto.SeverityError},
		{Code: "P050", Message: "bad field", File: sibling, Line: 7, Column: 2, Severity: schemagen_dto.SeverityError},
		{Code: "S001", Message: "ambiguous", File: directory, Severity: schemagen_dto.SeverityError},
		{Code: "S006", Message: "too big", File: path, Severity: schemagen_dto.SeverityWarning},
	}, path, nil)

	require.Len(t, converted, 4)
	for _, diagnostic := range converted {
		assert.Equal(t, path, diagnostic.SourcePath)
	}
	assert.Equal(t, ast_domain.Location{Line: 4, Column: 3}, converted[0].Location)
	assert.Equal(t, "v1_invoice.pwk: bad field", converted[1].Message)
	assert.Equal(t, ast_domain.Location{Line: 1, Column: 1}, converted[1].Location)
	assert.Equal(t, "ambiguous", converted[2].Message)
	assert.Equal(t, ast_domain.Location{Line: 1, Column: 1}, converted[2].Location)
	assert.Equal(t, ast_domain.Location{Line: 1, Column: 1}, converted[3].Location)
	assert.Equal(t, ast_domain.Warning, converted[3].Severity)
}

func TestSchemaDiagnosticsForDocument_ConvertsColumnsToUTF16(t *testing.T) {
	t.Parallel()
	path := filepath.Join(string(filepath.Separator), "project", "schemas", "shop.pwk")
	sibling := filepath.Join(string(filepath.Separator), "project", "schemas", "other.pwk")
	content := []byte("package shop\n\t// é 😀 x\n\tAB\n")

	converted := schemaDiagnosticsForDocument([]schemagen_dto.Diagnostic{
		{Code: "P050", Message: "after the emoji", File: path, Line: 2, Column: 9, Severity: schemagen_dto.SeverityError},
		{Code: "P050", Message: "on the emoji", File: path, Line: 2, Column: 7, Severity: schemagen_dto.SeverityError},
		{Code: "P050", Message: "after the accent", File: path, Line: 2, Column: 6, Severity: schemagen_dto.SeverityError},
		{Code: "P050", Message: "plain line", File: path, Line: 3, Column: 2, Severity: schemagen_dto.SeverityError},
		{Code: "P050", Message: "end of text", File: path, Line: 9, Column: 3, Severity: schemagen_dto.SeverityError},
		{Code: "P050", Message: "elsewhere", File: sibling, Line: 2, Column: 9, Severity: schemagen_dto.SeverityError},
	}, path, content)

	require.Len(t, converted, 6)
	assert.Equal(t, ast_domain.Location{Line: 2, Column: 10}, converted[0].Location)
	assert.Equal(t, ast_domain.Location{Line: 2, Column: 7}, converted[1].Location)
	assert.Equal(t, ast_domain.Location{Line: 2, Column: 6}, converted[2].Location)
	assert.Equal(t, ast_domain.Location{Line: 3, Column: 2}, converted[3].Location)
	assert.Equal(t, ast_domain.Location{Line: 9, Column: 3}, converted[4].Location)
	assert.Equal(t, ast_domain.Location{Line: 1, Column: 1}, converted[5].Location)

	lspDiagnostics := convertDiagnosticsToLSP(t.Context(), converted[:1], path)
	require.Len(t, lspDiagnostics, 1)
	assert.Equal(t, protocol.Position{Line: 1, Character: 9}, lspDiagnostics[0].Range.Start)
}

func TestSchemaDocument_OpenServesDocumentSymbols(t *testing.T) {
	fixture := newSchemaTestServer(t)
	_, documentURI := fixture.writeSchema(t, "schemas/order.pwk", schemaTestOrder)

	fixture.open(t, documentURI, schemaTestOrder)
	fixture.next(t)

	symbols, err := fixture.server.DocumentSymbol(t.Context(), &protocol.DocumentSymbolParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: documentURI},
	})
	require.NoError(t, err)
	require.Len(t, symbols, 1)
	symbol, ok := symbols[0].(protocol.DocumentSymbol)
	require.True(t, ok)
	assert.Equal(t, "Order", symbol.Name)
}

func TestSchemaDocument_DependantsSeeUnsavedImportsWithinTheCheckLimit(t *testing.T) {
	fixture := newSchemaTestServer(t)
	fixture.server.schemas = newSchemaDocuments(SchemaDocumentLimits{MaxConcurrentChecks: 1})
	shared := "package common\n\nschema common\n\ntype Point struct {\n\tX int32\n}\n"
	sharedPath, sharedURI := fixture.writeSchema(t, "schemas/_shared/common.pwk", shared)
	order := "package order\n\nschema order\n\nimport c \"_shared/common.pwk\"\n\n@root\ntype Order record {\n\tWhere c.Point\n}\n"
	_, orderURI := fixture.writeSchema(t, "schemas/order.pwk", order)
	invoice := "package invoice\n\nschema invoice\n\nimport \"_shared/common.pwk\"\n\n@root\ntype Invoice record {\n\tWhere Point\n}\n"
	_, invoiceURI := fixture.writeSchema(t, "schemas/invoice/invoice.pwk", invoice)

	fixture.open(t, orderURI, order)
	fixture.waitFor(t, orderURI, cleanDiagnostics)
	fixture.open(t, invoiceURI, invoice)
	fixture.waitFor(t, invoiceURI, cleanDiagnostics)
	fixture.open(t, sharedURI, shared)
	fixture.waitFor(t, sharedURI, cleanDiagnostics)

	locations, err := fixture.server.Definition(t.Context(), &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: orderURI},
			Position:     protocol.Position{Line: 8, Character: 10},
		},
	})
	require.NoError(t, err)
	require.Len(t, locations, 1)
	assert.Equal(t, sharedPath, locations[0].URI.Filename())
	assert.Equal(t, protocol.Range{Start: protocol.Position{Line: 4, Character: 5}, End: protocol.Position{Line: 4, Character: 10}}, locations[0].Range)

	fixture.change(t, sharedURI, 2, strings.Replace(shared, "X int32", "X Missing", 1))

	hasImportError := func(line uint32) func(*protocol.PublishDiagnosticsParams) bool {
		return func(params *protocol.PublishDiagnosticsParams) bool {
			return len(params.Diagnostics) > 0 && params.Diagnostics[0].Range.Start.Line == line
		}
	}
	dependants := fixture.waitForEach(t, hasImportError(4), orderURI, invoiceURI)
	assert.Contains(t, dependants[orderURI].Diagnostics[0].Message, "_shared/common.pwk")
	require.NotEmpty(t, dependants[orderURI].Diagnostics[0].RelatedInformation)
	assert.Equal(t, sharedPath, dependants[orderURI].Diagnostics[0].RelatedInformation[0].Location.URI.Filename())
	assert.Equal(t, protocol.DiagnosticSeverityError, dependants[invoiceURI].Diagnostics[0].Severity)
	content, err := os.ReadFile(sharedPath)
	require.NoError(t, err)
	assert.Equal(t, shared, string(content), "the dependants saw the unsaved buffer")

	require.NoError(t, fixture.server.DidCloseTextDocument(t.Context(), &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sharedURI},
	}))
	fixture.waitForEach(t, cleanDiagnostics, orderURI, invoiceURI)
}

func TestSplitSchemaChanges(t *testing.T) {
	t.Parallel()
	goChange := &protocol.FileEvent{URI: uri.File("/project/pkg/a.go"), Type: protocol.FileChangeTypeChanged}
	others, schemaChanged := splitSchemaChanges([]*protocol.FileEvent{
		goChange,
		{URI: uri.File("/project/schemas/order.pwk"), Type: protocol.FileChangeTypeCreated},
		nil,
	})

	assert.True(t, schemaChanged)
	assert.Equal(t, []*protocol.FileEvent{goChange, nil}, others)

	_, schemaChanged = splitSchemaChanges([]*protocol.FileEvent{goChange})
	assert.False(t, schemaChanged)
}

func TestWaitForSchemaDelay(t *testing.T) {
	t.Parallel()
	mockClock := clock.NewMockClock(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC))
	server := &Server{clock: mockClock}

	assert.True(t, server.waitForSchemaDelay(t.Context(), 0))

	done := make(chan bool, 1)
	go func() { done <- server.waitForSchemaDelay(t.Context(), time.Second) }()
	require.Eventually(t, func() bool { return mockClock.TimerCount() > 0 }, time.Second, time.Millisecond)
	mockClock.Advance(time.Second)
	assert.True(t, <-done)

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("stop"))
	assert.False(t, server.waitForSchemaDelay(ctx, time.Second))
	assert.False(t, server.waitForSchemaDelay(ctx, 0))
}

func TestModuleContext_SchemaServiceIsOffWithoutASchemasDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.26\n"), 0o600))
	module, err := NewModuleContext(t.Context(), root, &config.PathsConfig{SchemasSourceDir: new("")})
	require.NoError(t, err)

	service, err := module.SchemaService()

	assert.Nil(t, service)
	assert.ErrorIs(t, err, errNoSchemasDirectory)
}

func TestLogSchemaCheckFailure_DoesNotPanicForAnyCause(t *testing.T) {
	t.Parallel()
	failure := errors.New("disk full")

	assert.NotPanics(t, func() { logSchemaCheckFailure(t.Context(), "failed", "/project/schemas/order.pwk", failure) })

	cancelled, cancel := context.WithCancelCause(t.Context())
	cancel(errSchemaCheckSuperseded)
	assert.NotPanics(t, func() { logSchemaCheckFailure(cancelled, "failed", "/project/schemas/order.pwk", failure) })

	timedOut, cancelTimeout := context.WithCancelCause(t.Context())
	cancelTimeout(errSchemaCheckTimeout)
	assert.NotPanics(t, func() { logSchemaCheckFailure(timedOut, "failed", "/project/schemas/order.pwk", failure) })
}

func TestAcquireSlot_GivesUpWhenTheContextEnds(t *testing.T) {
	t.Parallel()
	slots := make(chan struct{}, 1)
	require.True(t, acquireSlot(t.Context(), slots))

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("stop"))
	assert.False(t, acquireSlot(ctx, slots))

	releaseSlot(slots)
	assert.Empty(t, slots)
}

func TestSchemaDocumentLimits_WithDefaults(t *testing.T) {
	t.Parallel()
	assert.Equal(t, SchemaDocumentLimits{
		ParseLimits:         new(schemagen_dto.Limits{}.WithDefaults()),
		MaxTotalBytes:       DefaultMaxTotalSchemaDocumentBytes,
		CheckTimeout:        DefaultSchemaCheckTimeout,
		MaxConcurrentChecks: DefaultMaxConcurrentSchemaChecks,
		MaxOpenDocuments:    DefaultMaxOpenSchemaDocuments,
		MaxDocumentBytes:    DefaultMaxSchemaDocumentBytes,
	}, SchemaDocumentLimits{}.withDefaults())

	custom := SchemaDocumentLimits{
		ParseLimits:         new(schemagen_dto.Limits{MaxDeclarations: 7}.WithDefaults()),
		MaxTotalBytes:       1,
		CheckTimeout:        time.Second,
		MaxConcurrentChecks: 3,
		MaxOpenDocuments:    4,
		MaxDocumentBytes:    5,
	}
	assert.Equal(t, custom, custom.withDefaults())
}

func TestFormatSchemaDocument(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	server := &Server{schemas: documents}
	unformatted := uri.File("/project/schemas/order.pwk")
	formatted := uri.File("/project/schemas/formatted.pwk")
	broken := uri.File("/project/schemas/broken.pwk")
	canonical, err := periwinkle.FormatContext(t.Context(), []byte(schemaTestOrder))
	require.NoError(t, err)

	for documentURI, content := range map[protocol.DocumentURI]string{
		unformatted: "package order\nschema order\n@root\ntype Order record {\nID uint64\n}\n",
		formatted:   string(canonical),
		broken:      "package order\ntype {",
	} {
		_, _, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(content), version: 1})
		require.NoError(t, err)
	}

	edits := server.formatSchemaDocument(t.Context(), unformatted)
	require.Len(t, edits, 1)
	assert.Equal(t, string(canonical), edits[0].NewText)
	assert.Equal(t, protocol.Position{Line: 0, Character: 0}, edits[0].Range.Start)

	assert.Empty(t, server.formatSchemaDocument(t.Context(), formatted), "an already formatted schema needs no edit")
	assert.Empty(t, server.formatSchemaDocument(t.Context(), broken), "an unparsable schema is left alone")
	assert.Empty(t, server.formatSchemaDocument(t.Context(), uri.File("/project/schemas/closed.pwk")))
}

func TestFormatting_RoutesSchemaDocuments(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	server := &Server{schemas: documents, formattingEnabled: true}
	documentURI := uri.File("/project/schemas/order.pwk")
	_, _, err := documents.update(schemaUpdate{uri: documentURI, content: []byte("package order\nschema order\n@root\ntype Order record {\nID uint64\n}\n"), version: 1})
	require.NoError(t, err)

	edits, err := server.Formatting(t.Context(), &protocol.DocumentFormattingParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: documentURI},
	})
	require.NoError(t, err)
	require.Len(t, edits, 1)
}

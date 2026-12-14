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

package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_config_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
	"piko.sh/piko/internal/persistence/persistence_schema/wal_records_pwk"
	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
	"piko.sh/piko/internal/storage/storage_schema/storage_meta_pwk"
	"piko.sh/piko/internal/templater/templater_schema/page_metadata_pwk"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

func TestBuiltinSchemasMatchTheGeneratedReaders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		schema          *builtinSchema
		name            string
		compatibilityID uint64
		rootSectionID   uint16
	}{
		{name: "manifest", schema: manifestSchema, compatibilityID: manifest_pwk.ExpectedManifestSchemaCompatibilityID, rootSectionID: manifest_pwk.RootManifestSectionID},
		{name: "i18n", schema: i18nSchema, compatibilityID: i18n_pwk.ExpectedI18nManifestSchemaCompatibilityID, rootSectionID: i18n_pwk.RootI18nManifestSectionID},
		{name: "search", schema: searchSchema, compatibilityID: search_index_pwk.ExpectedSearchIndexSchemaCompatibilityID, rootSectionID: search_index_pwk.RootSearchIndexSectionID},
		{name: "collection", schema: collectionSchema, compatibilityID: collection_pwk.ExpectedStaticCollectionSchemaCompatibilityID, rootSectionID: collection_pwk.RootStaticCollectionSectionID},
		{name: "artefact", schema: artefactSchema, compatibilityID: artefact_meta_pwk.ExpectedArtefactMetadataSchemaCompatibilityID, rootSectionID: artefact_meta_pwk.RootArtefactMetadataSectionID},
		{name: "profile settings", schema: artefactSchema, compatibilityID: artefact_meta_pwk.ExpectedProfileSettingsSchemaCompatibilityID, rootSectionID: artefact_meta_pwk.RootProfileSettingsSectionID},
		{name: "template ast", schema: templateASTSchema, compatibilityID: template_ast_pwk.ExpectedTemplateASTSchemaCompatibilityID, rootSectionID: template_ast_pwk.RootTemplateASTSectionID},
		{name: "diagnostic list", schema: templateASTSchema, compatibilityID: template_ast_pwk.ExpectedDiagnosticListSchemaCompatibilityID, rootSectionID: template_ast_pwk.RootDiagnosticListSectionID},
		{name: "type data", schema: typeDataSchema, compatibilityID: type_data_pwk.ExpectedTypeDataSchemaCompatibilityID, rootSectionID: type_data_pwk.RootTypeDataSectionID},
		{name: "type cache header", schema: typeDataSchema, compatibilityID: type_data_pwk.ExpectedTypeCacheHeaderSchemaCompatibilityID, rootSectionID: type_data_pwk.RootTypeCacheHeaderSectionID},
		{name: "page metadata", schema: pageMetadataSchema, compatibilityID: page_metadata_pwk.ExpectedPageMetadataSchemaCompatibilityID, rootSectionID: page_metadata_pwk.RootPageMetadataSectionID},
		{name: "annotation entry", schema: annotationEntrySchema, compatibilityID: annotation_entry_pwk.ExpectedAnnotationEntrySchemaCompatibilityID, rootSectionID: annotation_entry_pwk.RootAnnotationEntrySectionID},
		{name: "generation record", schema: generationStateSchema, compatibilityID: generation_state_pwk.ExpectedGenerationRecordSchemaCompatibilityID, rootSectionID: generation_state_pwk.RootGenerationRecordSectionID},
		{name: "commit journal", schema: generationStateSchema, compatibilityID: generation_state_pwk.ExpectedCommitJournalSchemaCompatibilityID, rootSectionID: generation_state_pwk.RootCommitJournalSectionID},
		{name: "page output ledger", schema: generationStateSchema, compatibilityID: generation_state_pwk.ExpectedPageOutputLedgerSchemaCompatibilityID, rootSectionID: generation_state_pwk.RootPageOutputLedgerSectionID},
		{name: "export entry", schema: exportCacheSchema, compatibilityID: export_cache_pwk.ExpectedExportEntrySchemaCompatibilityID, rootSectionID: export_cache_pwk.RootExportEntrySectionID},
		{name: "listing entry", schema: exportCacheSchema, compatibilityID: export_cache_pwk.ExpectedListingEntrySchemaCompatibilityID, rootSectionID: export_cache_pwk.RootListingEntrySectionID},
		{name: "artefact record", schema: walRecordsSchema, compatibilityID: wal_records_pwk.ExpectedArtefactRecordSchemaCompatibilityID, rootSectionID: wal_records_pwk.RootArtefactRecordSectionID},
		{name: "task record", schema: walRecordsSchema, compatibilityID: wal_records_pwk.ExpectedTaskRecordSchemaCompatibilityID, rootSectionID: wal_records_pwk.RootTaskRecordSectionID},
		{name: "task config", schema: taskConfigSchema, compatibilityID: task_config_pwk.ExpectedTaskConfigSchemaCompatibilityID, rootSectionID: task_config_pwk.RootTaskConfigSectionID},
		{name: "task data", schema: orchestratorTasksSchema, compatibilityID: task_data_pwk.ExpectedTaskDataSchemaCompatibilityID, rootSectionID: task_data_pwk.RootTaskDataSectionID},
		{name: "event", schema: orchestratorTasksSchema, compatibilityID: task_data_pwk.ExpectedEventSchemaCompatibilityID, rootSectionID: task_data_pwk.RootEventSectionID},
		{name: "object metadata", schema: storageMetaSchema, compatibilityID: storage_meta_pwk.ExpectedObjectMetadataSchemaCompatibilityID, rootSectionID: storage_meta_pwk.RootObjectMetadataSectionID},
		{name: "transformer chain", schema: storageMetaSchema, compatibilityID: storage_meta_pwk.ExpectedTransformerChainSchemaCompatibilityID, rootSectionID: storage_meta_pwk.RootTransformerChainSectionID},
		{name: "telemetry batch", schema: telemetrySchema, compatibilityID: telemetry_pwk.ExpectedTelemetryBatchSchemaCompatibilityID, rootSectionID: telemetry_pwk.RootTelemetryBatchSectionID},
		{name: "ingest ack", schema: telemetrySchema, compatibilityID: telemetry_pwk.ExpectedIngestAckSchemaCompatibilityID, rootSectionID: telemetry_pwk.RootIngestAckSectionID},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			header := wire.Header{SchemaCompatibilityID: testCase.compatibilityID, RootSectionID: testCase.rootSectionID}
			matched, err := testCase.schema.matches(&header)
			require.NoError(t, err)
			assert.True(t, matched)

			header.RootSectionID = 0
			matched, err = testCase.schema.matches(&header)
			require.NoError(t, err)
			assert.False(t, matched)
		})
	}
}

func TestBuiltinSchemaReportsAnInvalidSchema(t *testing.T) {
	t.Parallel()

	broken := newBuiltinSchema("broken.pwk", "schema {", nil)
	_, err := broken.matches(&wire.Header{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broken.pwk")

	_, err = broken.inspect(t.Context(), buildTestManifestFile(t))
	require.Error(t, err)
}

func TestBuiltinLineageReportsMissingRevisions(t *testing.T) {
	t.Parallel()

	empty := newBuiltinLineage(func() (map[string]string, error) { return nil, nil }, nil)
	_, err := empty.matches(&wire.Header{})
	require.ErrorIs(t, err, errInspectNoEmbeddedSchema)

	readErr := errors.New("unreadable")
	failing := newBuiltinLineage(func() (map[string]string, error) { return nil, readErr }, nil)
	_, err = failing.inspect(t.Context(), buildTestManifestFile(t))
	require.ErrorIs(t, err, readErr)
}

func TestBuiltinSchemaReportsImportFailures(t *testing.T) {
	t.Parallel()

	source := pagecontract_schema.Source()

	missing := newBuiltinSchemaWithImports("manifest.pwk", source, nil, nil)
	_, err := missing.matches(&wire.Header{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "manifest.pwk")

	readErr := errors.New("unreadable")
	failing := newBuiltinSchemaWithImports("manifest.pwk", source, func() (map[string]string, error) {
		return nil, readErr
	}, nil)
	_, err = failing.matches(&wire.Header{})
	require.ErrorIs(t, err, readErr)

	invalid := newBuiltinSchemaWithImports("manifest.pwk", source, func() (map[string]string, error) {
		return map[string]string{"../escape.pwk": ""}, nil
	}, nil)
	_, err = invalid.matches(&wire.Header{})
	require.Error(t, err)
}

func TestBuiltinSchemaRejectsOtherFrames(t *testing.T) {
	t.Parallel()

	_, err := manifestSchema.inspect(t.Context(), []byte("PWK"))
	require.Error(t, err)

	_, err = i18nSchema.inspect(t.Context(), buildTestManifestFile(t))
	require.ErrorIs(t, err, errSchemaInspectNoRevision)
}

func TestBuiltinSchemaInspectStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	cause := errors.New("stopped by the test")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	_, err := manifestSchema.inspect(ctx, buildTestManifestFile(t))
	require.ErrorIs(t, err, cause)
}

func TestInspectFrameJSONRejectsANilSchema(t *testing.T) {
	t.Parallel()

	output, err := inspectFrameJSON(t.Context(), nil, nil, nil, 0)
	require.Error(t, err)
	assert.Nil(t, output)
}

func TestBuiltinSchemas_RegisterLimitsForEveryRoot(t *testing.T) {
	t.Parallel()

	for typeName, handler := range inspectHandlers {
		if handler.schema == nil {
			continue
		}
		revisions, err := handler.schema.parse()
		require.NoError(t, err, typeName)
		for index := range revisions {
			for root := range rootSectionsOf(revisions[index].schema) {
				assert.NotNil(t, handler.schema.limits.forRoot(root), "%s has no reader limits for root %s", typeName, root)
			}
		}
	}
}

func TestInspectionLimits_RelaxTheChecksumAndFingerprint(t *testing.T) {
	t.Parallel()

	reader := wire.DefaultVerifyLimits(wire.WithMaxBytes(64), wire.WithRequireChecksum(true), wire.WithRequireFingerprint())
	relaxed := inspectionLimits(&reader)
	assert.False(t, relaxed.RequireChecksum)
	assert.False(t, relaxed.RequireFingerprint)
	assert.Equal(t, uint64(64), relaxed.MaxBytes)
	assert.True(t, reader.RequireChecksum, "the reader's limits are not changed")
}

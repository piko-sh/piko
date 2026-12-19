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

package bootstrap

import (
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/persistence"
	"piko.sh/piko/internal/quickpackages"
	"piko.sh/piko/internal/registry/registry_schema"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/storage/storage_schema"
	"piko.sh/piko/internal/templater/templater_adapters"
)

// configureFrameLimits applies the resolved limits to frame readers and writers.
//
// Collections and search indexes open lazily, so these limits also apply to
// data registered before configuration. Each package uses its own defaults
// until the container supplies limits.
func (c *Container) configureFrameLimits() {
	build := &c.serverConfig.Build
	collection_domain.ConfigureStaticCollectionLimits(collection_adapters.CollectionLimits{
		MaxBytes: deref(build.CollectionMaxBytes, 0),
		MaxItems: deref(build.CollectionMaxItems, 0),
	})
	search_adapters.ConfigureFrameLimits(search_adapters.FrameLimits{
		MaxIndexBytes:  deref(build.SearchIndexMaxBytes, 0),
		MaxRecords:     deref(build.SearchIndexMaxRecords, 0),
		MaxStrings:     deref(build.SearchIndexMaxStrings, 0),
		MaxPrefixTerms: deref(build.SearchMaxPrefixTerms, 0),
	})
	ast_adapters.ConfigureFrameLimits(ast_adapters.FrameLimits{MaxFrameBytes: deref(build.ASTCacheMaxFrameBytes, 0)})
	coordinator_adapters.ConfigureFrameLimits(c.effectiveAnnotationCacheLimits().frameLimits())
	generator_domain.ConfigureFrameLimits(generator_domain.FrameLimits{
		MaxJournalBytes:      deref(build.GenerationCommitMaxJournalBytes, 0),
		MaxPageOutputRecords: deref(build.PageOutputMaxRecords, 0),
		MaxJournalEntries:    deref(build.GenerationCommitMaxFiles, 0),
	})
	orchestrator_domain.ConfigureFrameLimits(c.taskDataCodec())
	persistence.ConfigureFrameLimits(persistence.FrameLimits{
		TaskData:       c.taskDataCodec(),
		MaxRecordBytes: deref(build.PersistenceMaxRecordBytes, 0),
	})
	i18n_adapters.ConfigureFrameLimits(i18n_adapters.FrameLimits{
		MaxManifestBytes: deref(build.I18nManifestMaxBytes, 0),
	})
	inspector_adapters.ConfigureFrameLimits(inspector_adapters.FrameLimits{
		MaxFileBytes: c.typeCacheMaxFileBytes(),
	})
	pagecontract_adapters.ConfigureFrameLimits(pagecontract_adapters.FrameLimits{
		MaxManifestBytes: c.manifestMaxBytes(),
	})
	quickpackages.ConfigureFrameLimits(quickpackages.FrameLimits{
		MaxGoListOutputBytes: int64(deref(build.TypeLoadMaxGoListOutputBytes, 0)),
		MaxExportEntryBytes:  deref(build.TypeLoadMaxExportEntryBytes, 0),
	})
	registry_schema.ConfigureFrameLimits(registry_schema.FrameLimits{
		MaxMetadataBytes: deref(build.RegistryMetadataMaxBytes, 0),
	})
	storage_schema.ConfigureFrameLimits(storage_schema.FrameLimits{
		MaxObjectMetadataBytes:   deref(build.StorageObjectMetadataMaxBytes, 0),
		MaxTransformerChainBytes: deref(build.StorageTransformerChainMaxBytes, 0),
	})
	templater_adapters.ConfigureFrameLimits(templater_adapters.FrameLimits{MaxPageMetadataBytes: 0})
}

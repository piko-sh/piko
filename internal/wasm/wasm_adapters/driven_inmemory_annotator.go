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

package wasm_adapters

import (
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// NewInMemoryAnnotatorService creates an AnnotatorService set up for in-memory use in
// WASM contexts.
//
// Takes sources (map[string]string) which maps file paths to their contents.
// Takes moduleName (string) which is the Go module name for the project.
// Takes stdlib (inspector_domain.PackageSet) which serves the pre-bundled standard
// library types.
//
// Returns annotator_domain.AnnotatorPort which is the configured annotator.
func NewInMemoryAnnotatorService(
	sources map[string]string,
	moduleName string,
	stdlib inspector_domain.PackageSet,
) annotator_domain.AnnotatorPort {
	fsReader := NewInMemoryFSReader(sources)

	resolver := newInMemoryResolver(moduleName, "")

	cache := NewNoOpComponentCache()

	typeBuilderConfig := inspector_dto.Config{}
	typeBuilderConfig.ModuleName = moduleName
	typeBuilderConfig.BaseDir = "."
	typeBuilder := inspector_domain.NewTypeBuilder(
		typeBuilderConfig,
		inspector_domain.WithLiteModePackages(stdlib),
	)

	profile := annotator_domain.PlaygroundAnnotatorProfile()

	return annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver:            resolver,
		FSReader:            fsReader,
		Cache:               cache,
		CollectionService:   nil,
		TypeInspector:       annotator_domain.NewTypeInspectorBuilderAdapter(typeBuilder.PrepareLite),
		TypeInspectorConfig: nil,
		CSSProcessor:        profile.NewCSSProcessor(resolver),
		PathsConfig: annotator_domain.AnnotatorPathsConfig{
			PagesSourceDir:    "pages",
			PartialsSourceDir: "partials",
			EmailsSourceDir:   "",
			PdfsSourceDir:     "",
			E2ESourceDir:      "",
			AssetsSourceDir:   "",
			PartialServePath:  "",
			ArtefactServePath: "",
		},
		CompilationLogLevel:   profile.CompilationLogLevel,
		ComponentRegistry:     nil,
		InMemoryMode:          true,
		AssetsConfig:          nil,
		GlobalTranslationKeys: nil,
		DebugLogDir:           profile.DebugLogDir,
		EnableDebugLogFiles:   profile.EnableDebugLogFiles,
	})
}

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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

// GetMainComponent finds the main virtual component for an annotation result.
//
// Takes result (*annotator_dto.AnnotationResult) which provides the annotated AST and
// virtual module data to search.
//
// Returns *annotator_dto.VirtualComponent which is the main component found.
// Returns error when result is nil, missing required data, or when the component cannot
// be found due to internal data problems.
func GetMainComponent(result *annotator_dto.AnnotationResult) (*annotator_dto.VirtualComponent, error) {
	if result == nil || result.AnnotatedAST == nil || result.AnnotatedAST.SourcePath == nil ||
		result.VirtualModule == nil || result.VirtualModule.Graph == nil {
		return nil, errors.New("internal error: annotation result is missing required data to find main component")
	}

	sourcePath := *result.AnnotatedAST.SourcePath
	hashedName, ok := result.VirtualModule.Graph.PathToHashedName[sourcePath]
	if !ok {
		return nil, fmt.Errorf("internal error: inconsistency, could not find hash for source path '%s'", sourcePath)
	}

	vc, ok := result.VirtualModule.ComponentsByHash[hashedName]
	if !ok {
		return nil, fmt.Errorf("internal error: inconsistency, could not find virtual component for hash '%s'", hashedName)
	}

	return vc, nil
}

// extractCollectionItemsFromModule groups virtual page instances by collection in
// hashed-name order.
//
// Takes vm (*annotator_dto.VirtualModule) which contains the components and instances to
// process.
//
// Returns map[string][]collection_dto.ContentItem which maps each collection name to its
// content items.
func extractCollectionItemsFromModule(vm *annotator_dto.VirtualModule) map[string][]collection_dto.ContentItem {
	collectionItems := make(map[string][]collection_dto.ContentItem)

	for _, hash := range slices.Sorted(maps.Keys(vm.ComponentsByHash)) {
		vc := vm.ComponentsByHash[hash]
		if !isCollectionTemplate(vc) {
			continue
		}
		for _, instance := range vc.VirtualInstances {
			if item, ok := convertVirtualInstanceToContentItem(instance); ok {
				collectionItems[vc.Source.CollectionName] = append(collectionItems[vc.Source.CollectionName], item)
			}
		}
	}

	return collectionItems
}

// isCollectionTemplate checks if a component is a collection template with instances.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component to check.
//
// Returns bool which is true when the component has a collection name and at least one
// virtual instance.
func isCollectionTemplate(vc *annotator_dto.VirtualComponent) bool {
	return vc.Source.HasCollection && vc.Source.CollectionName != "" && len(vc.VirtualInstances) > 0
}

// convertVirtualInstanceToContentItem converts a VirtualPageInstance to a ContentItem by
// extracting page data, content AST, excerpt AST, and raw content from the instance's
// InitialProps.
//
// Takes instance (annotator_dto.VirtualPageInstance) which is the virtual page to
// convert.
//
// Returns collection_dto.ContentItem which contains the converted content data.
// Returns bool which is false if the instance has no InitialProps.
func convertVirtualInstanceToContentItem(instance annotator_dto.VirtualPageInstance) (collection_dto.ContentItem, bool) {
	if instance.InitialProps == nil {
		return collection_dto.ContentItem{}, false
	}

	item := collection_dto.ContentItem{}
	item.ID = instance.Slug
	item.Slug = instance.Slug
	item.Metadata = make(map[string]any)

	if pageData, ok := instance.InitialProps["page"].(map[string]any); ok {
		item.Metadata = pageData
	}
	if contentAST, ok := instance.InitialProps["contentAST"].(*ast_domain.TemplateAST); ok {
		item.ContentAST = contentAST
	}
	if excerptAST, ok := instance.InitialProps["excerptAST"].(*ast_domain.TemplateAST); ok {
		item.ExcerptAST = excerptAST
	}
	if rawContent, ok := instance.InitialProps["rawContent"].(string); ok {
		item.RawContent = rawContent
	}

	return item, true
}

// logCodeEmissionDebug logs debug details about generated code.
//
// Takes sourcePath (string) which is the path to the source file.
// Takes code ([]byte) which is the generated code to log.
func logCodeEmissionDebug(ctx context.Context, sourcePath string, code []byte) {
	_, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Code emission complete",
		logger_domain.String(logger_domain.KeySource, sourcePath),
		logger_domain.Bool("has_init", strings.Contains(string(code), "func init()")),
		logger_domain.Bool("has_register", strings.Contains(string(code), "RegisterASTFunc")),
		logger_domain.Bool("has_buildast", strings.Contains(string(code), "func BuildAST")),
		logger_domain.Int("code_length", len(code)))
}

// ensureDistPackageExists checks if the dist directory and a placeholder generated.go
// file exist to ensure it is a valid Go package. If either is missing, it creates them.
//
// Takes baseDir (string) which is the absolute path to the project root.
// Takes sandbox (safedisk.Sandbox) which is an optional sandbox rooted at baseDir. When
// nil, a sandbox is created from the base directory.
// Takes factory (safedisk.Factory) which creates that sandbox when set.
//
// Returns error when the sandbox cannot be created, the placeholder file status cannot be
// checked, or directory or file creation fails.
func ensureDistPackageExists(ctx context.Context, baseDir string, sandbox safedisk.Sandbox, factory safedisk.Factory) error {
	ctx, l := logger_domain.From(ctx, log)
	outputDistDir := filepath.Join(baseDir, distDir)
	placeholderFileName := "generated.go"

	baseSandbox := sandbox
	var shouldClose bool
	if baseSandbox == nil {
		if factory == nil {
			return fmt.Errorf("failed to create sandbox for base directory '%s': %w", baseDir, errMissingBaseSandbox)
		}
		var err error
		baseSandbox, err = factory.Create("ensure dist package", baseDir, safedisk.ModeReadWrite)
		if err != nil {
			return fmt.Errorf("failed to create sandbox for base directory '%s': %w", baseDir, err)
		}
		shouldClose = true
	}
	if shouldClose {
		defer func() { _ = baseSandbox.Close() }()
	}

	placeholderRelPath := filepath.Join(distDir, placeholderFileName)
	_, err := baseSandbox.Stat(placeholderRelPath)
	if err == nil {
		l.Internal(ctx, "Placeholder 'dist/generated.go' already exists.")
		return nil
	}

	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to check status of placeholder file '%s': %w", placeholderRelPath, err)
	}

	l.Internal(ctx, "Placeholder 'dist/generated.go' not found. Ensuring it and its parent directory exist.")

	if err := baseSandbox.MkdirAll(distDir, DirectoryPermission); err != nil {
		return fmt.Errorf("failed to create dist directory at '%s': %w", outputDistDir, err)
	}

	if err := baseSandbox.WriteFile(placeholderRelPath, []byte(distPackageBoilerplate), FilePermission); err != nil {
		return fmt.Errorf("failed to write placeholder 'generated.go' in dist directory: %w", err)
	}

	l.Internal(ctx, "Successfully created placeholder 'dist/generated.go'.")
	return nil
}

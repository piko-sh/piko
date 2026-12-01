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

package annotator_domain

import (
	"context"
	"fmt"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// componentSource serves a fast-path refresh the shared components and memoised facts of
// the contents it compares, in the module being built.
type componentSource struct {
	// facts is the facts source over the component cache.
	facts *ComponentFactsSource

	// resolver identifies the module being built.
	resolver resolver_domain.ResolverPort
}

// component returns the shared, read-only component of a content.
//
// Takes path (string) which is the component file.
// Takes content ([]byte) which is the file content.
//
// Returns *annotator_dto.ParsedComponent which is the component, or a partial component
// alongside an error.
// Returns error when the content does not parse cleanly.
func (c componentSource) component(ctx context.Context, path string, content []byte) (*annotator_dto.ParsedComponent, error) {
	return c.facts.Component(ctx, c.resolver, path, content)
}

// factsOf returns the memoised facts of a content.
//
// Takes path (string) which is the component file.
// Takes content ([]byte) which is the file content.
//
// Returns annotator_dto.ComponentFacts which are the facts.
// Returns error when the content's blocks or imports cannot be parsed.
func (c componentSource) factsOf(ctx context.Context, path string, content []byte) (annotator_dto.ComponentFacts, error) {
	return c.facts.ComponentFacts(ctx, c.resolver, path, content)
}

// phase1DigestOf returns the cached introspection digest or computes one from the
// component.
//
// Takes path (string) which is the component file.
// Takes content ([]byte) which is the file content, or nil when unknown.
// Takes component (*annotator_dto.ParsedComponent) which is the component built from the
// content, used when its facts are unavailable.
//
// Returns string which is the digest.
func (c componentSource) phase1DigestOf(
	ctx context.Context,
	path string,
	content []byte,
	component *annotator_dto.ParsedComponent,
) string {
	if content != nil {
		facts, err := c.factsOf(ctx, path, content)
		if err == nil && !strings.HasPrefix(facts.Phase1Digest, unparsablePhase1Prefix) {
			return facts.Phase1Digest
		}
	}
	return Phase1ProjectionOf(component).Digest()
}

// reparseMutableComponentData refreshes a template edit whose introspection inputs still
// match.
//
// The result is a shallow copy of the parsed component and shares the snapshot's script
// and graph classification.
//
// Takes source (componentSource) which serves components and facts.
// Takes cached (*annotator_dto.ParsedComponent) which supplies the original script
// analysis and remains unchanged.
// Takes previous ([]byte) which is the content the snapshot was built from, or nil when
// unknown.
// Takes fileData ([]byte) which is the component file's current content.
//
// Returns *annotator_dto.ParsedComponent which holds the refreshed template and shared
// cached script data.
// Returns error when parsing yields no component or introspection inputs differ. The
// latter error wraps ErrIntrospectionStale.
func reparseMutableComponentData(
	ctx context.Context,
	source componentSource,
	cached *annotator_dto.ParsedComponent,
	previous, fileData []byte,
) (*annotator_dto.ParsedComponent, error) {
	sourcePath := cached.SourcePath
	fresh, err := source.component(ctx, sourcePath, fileData)
	if fresh == nil {
		return nil, fmt.Errorf("failed to parse SFC for '%s': %w", sourcePath, err)
	}
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Parse error during refresh (will be caught in annotation phase)",
			logger_domain.String(logKeyPath, sourcePath),
			logger_domain.Error(err))
	}

	refreshed := new(*fresh)
	graftIntrospectionOwnedFields(refreshed, cached)
	freshContent := fileData
	if previous == nil {
		freshContent = nil
	}
	before := source.phase1DigestOf(ctx, sourcePath, previous, cached)
	after := source.phase1DigestOf(ctx, sourcePath, freshContent, refreshed)
	if err := admitRefresh(sourcePath, before, after); err != nil {
		return nil, err
	}
	return refreshed, nil
}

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

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// ComponentFactsPort provides the script hash, imports and introspection and interface
// digests for .pk content.
type ComponentFactsPort interface {
	// ComponentFacts returns the facts of one .pk content.
	//
	// Takes resolver (resolver_domain.ResolverPort) which identifies the module the content
	// is built in.
	// Takes path (string) which is the .pk file path.
	// Takes content ([]byte) which is the file content.
	//
	// Returns annotator_dto.ComponentFacts which are the content's facts.
	// Returns error when the content's blocks or imports cannot be parsed.
	ComponentFacts(
		ctx context.Context,
		resolver resolver_domain.ResolverPort,
		path string,
		content []byte,
	) (annotator_dto.ComponentFacts, error)
}

// WithComponentFacts sets the source of component facts.
//
// Without it the coordinator uses its annotator when the annotator serves facts, and
// otherwise a facts source of its own that does not share parses.
//
// Takes port (ComponentFactsPort) which serves the facts.
//
// Returns CoordinatorOption which configures the source.
func WithComponentFacts(port ComponentFactsPort) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.componentFacts = port
	}
}

// componentFactsFor selects the coordinator's facts source.
//
// Takes configured (ComponentFactsPort) which is the source set by option, or nil.
// Takes annotator (annotator_domain.AnnotatorPort) which may serve facts itself.
//
// Returns ComponentFactsPort which is the configured source, the annotator, or a
// standalone source.
func componentFactsFor(configured ComponentFactsPort, annotator annotator_domain.AnnotatorPort) ComponentFactsPort {
	if configured != nil {
		return configured
	}
	if facts, ok := annotator.(ComponentFactsPort); ok {
		return facts
	}
	return annotator_domain.NewComponentFactsSource(nil, annotator_domain.AnnotatorPathsConfig{})
}

// componentFactsSource returns the service's facts source, selecting one for a service
// built without its constructor.
//
// Returns ComponentFactsPort which serves component facts.
func (s *coordinatorService) componentFactsSource() ComponentFactsPort {
	if s.componentFacts != nil {
		return s.componentFacts
	}
	return componentFactsFor(nil, s.annotator)
}

// scriptFactsFrom converts a content's component facts to the coordinator's memo entry.
//
// Takes facts (annotator_dto.ComponentFacts) which are the content's facts.
//
// Returns scriptFacts which is the memo entry.
func scriptFactsFrom(facts annotator_dto.ComponentFacts) scriptFacts {
	return scriptFacts{
		scriptHash:        facts.ScriptHash,
		phase1Digest:      facts.Phase1Digest,
		interfaceDigest:   facts.InterfaceDigest,
		pkImports:         facts.PKImports,
		contentModulePath: facts.ContentModulePath,
	}
}

// ComponentFacts retrieves the parse-derived facts shared by concurrent builds and
// analysis scheduling.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module the content
// is built in, or nil when unknown.
// Takes path (string) which is the .pk file path.
// Takes content ([]byte) which is the file content.
//
// Returns annotator_dto.ComponentFacts which are the content's facts.
// Returns error when the content's blocks or imports cannot be parsed.
func (s *coordinatorService) ComponentFacts(
	ctx context.Context,
	resolver resolver_domain.ResolverPort,
	path string,
	content []byte,
) (annotator_dto.ComponentFacts, error) {
	return s.componentFactsSource().ComponentFacts(ctx, resolver, path, content)
}

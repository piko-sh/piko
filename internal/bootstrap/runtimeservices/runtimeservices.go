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

package runtimeservices

import (
	"context"
	"errors"
	"sync/atomic"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_domain"
)

// BodyRenderer renders a compiled body with the app's asset registry and CSRF service.
type BodyRenderer interface {
	// RenderDirectBodyToString renders the compiled body and takes ownership of the
	// template.
	//
	// Takes template (*ast_domain.TemplateAST) which holds the compiled page body.
	// Takes pageID (string) which identifies the page.
	//
	// Returns string which contains the rendered HTML.
	// Returns error which reports a rendering failure.
	RenderDirectBodyToString(ctx context.Context, template *ast_domain.TemplateAST, pageID string) (string, error)
}

var (
	// errNotInitialised is returned when the search service is requested before a container
	// has published its source.
	errNotInitialised = errors.New("piko: search service accessed before framework initialisation; " +
		"ensure piko.New() has been called and the server is running")

	// searchServiceSource holds the published search service source, or nil before
	// publication.
	searchServiceSource atomic.Pointer[func() (collection_domain.SearchServicePort, error)]

	// bodyRendererSource holds the published body renderer source, or nil before
	// publication.
	bodyRendererSource atomic.Pointer[func() BodyRenderer]
)

// SetSearchServiceSource publishes the search service provider or withdraws it when nil.
//
// Takes source (func() (collection_domain.SearchServicePort, error)) which returns the
// search service, creating it on first use.
func SetSearchServiceSource(source func() (collection_domain.SearchServicePort, error)) {
	if source == nil {
		searchServiceSource.Store(nil)
		return
	}
	searchServiceSource.Store(&source)
}

// SearchService returns the search service from the published source.
//
// Returns collection_domain.SearchServicePort which is the configured search service.
// Returns error when no source has been published or the source fails.
func SearchService() (collection_domain.SearchServicePort, error) {
	source := searchServiceSource.Load()
	if source == nil {
		return nil, errNotInitialised
	}
	return (*source)()
}

// SetBodyRendererSource publishes the running app's body renderer source or withdraws it
// when nil.
//
// Takes source (func() BodyRenderer) which returns the app's renderer, creating it on
// first use, or nil when the app has none.
func SetBodyRendererSource(source func() BodyRenderer) {
	if source == nil {
		bodyRendererSource.Store(nil)
		return
	}
	bodyRendererSource.Store(&source)
}

// AppBodyRenderer returns the running app's body renderer.
//
// Returns BodyRenderer which renders with the app's dependencies.
// Returns bool which is false when no app has published a renderer.
func AppBodyRenderer() (BodyRenderer, bool) {
	source := bodyRendererSource.Load()
	if source == nil {
		return nil, false
	}
	renderer := (*source)()
	return renderer, renderer != nil
}

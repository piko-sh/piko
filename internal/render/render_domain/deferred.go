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

// deferred.go implements the server half of deferred component loading.
//
// A page marks a component tag with piko:load="idle" or piko:load="manual".
// A tag carrying either policy is left out of the component modulepreload and
// script tags, so its module is neither fetched nor evaluated with the page's
// critical path; instead the page carries a small JSON manifest of
// {tag: {js, integrity, load}} that the application uses to load the module
// on demand.
//
// The policy is per tag per page and eager wins: a tag used eagerly anywhere
// on the page stays eager, because an element that is upgraded at first paint
// must not depend on a later load (ast_domain.DeferredComponentPolicies). The
// attribute is otherwise inert; a page that never sets it renders exactly as
// before. The generator records each page's policies in its metadata, so
// html-target (direct writer) pages, which render without a tree, defer too.
package render_domain

import (
	"encoding/json"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// deferredManifestID is the element the manifest is written into. The
	// application reads it by this id; changing it is a public change.
	deferredManifestID = "piko-deferred-components"

	// deferredManifestSchema names the manifest's shape.
	deferredManifestSchema = "piko.deferred-components/1"
)

// deferredComponent is one entry of the deferred manifest.
type deferredComponent struct {
	// JS is the component module's served URL.
	JS string `json:"js"`

	// Integrity is the module's SRI hash, when the build has one.
	Integrity string `json:"integrity,omitempty"`

	// Load is "idle" or "manual".
	Load string `json:"load"`
}

// deferredManifest is the whole JSON island.
type deferredManifest struct {
	Schema     string                       `json:"schema"`
	Components map[string]deferredComponent `json:"components"`
}

// deferredTags returns the component tags a page defers and the policy each
// carries.
//
// Compiled pages carry the policies in their metadata, computed from the template
// at build time; an html-target page has no render tree to read them from, so the
// metadata is the only source there. A page whose metadata does not carry them
// (one rendered from a cached or hand-built tree) has them read from its tree.
//
// Takes metadata (*templater_dto.InternalMetadata) which is the page's render
// metadata; it may be nil.
// Takes tree (*ast_domain.TemplateAST) which is the page's template; it may be
// nil or, for an html-target page, hold no nodes.
//
// Returns map[string]string which maps each deferred tag to "idle" or "manual";
// nil when nothing is deferred.
func deferredTags(metadata *templater_dto.InternalMetadata, tree *ast_domain.TemplateAST) map[string]string {
	if metadata != nil && metadata.DeferredComponents != nil {
		return metadata.DeferredComponents
	}
	return ast_domain.DeferredComponentPolicies(tree)
}

// deferredManifestHTML renders the deferred manifest as a JSON island the
// application reads from the page. The JSON encoder escapes HTML-significant
// characters, so a component path cannot close the script element.
//
// Takes components (map[string]deferredComponent) which is the manifest's set.
//
// Returns string which is the script element, or "" when nothing is deferred.
func deferredManifestHTML(components map[string]deferredComponent) (string, error) {
	if len(components) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(deferredManifest{Schema: deferredManifestSchema, Components: components})
	if err != nil {
		return "", fmt.Errorf("encode deferred component manifest: %w", err)
	}
	return `<script type="application/json" id="` + deferredManifestID + `">` + string(encoded) + `</script>`, nil
}

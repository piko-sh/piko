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

package annotator_dto

// ComponentFacts holds immutable facts about .pk content for build keys and fast-path
// admission.
//
// The facts are cached by module root, module name, path and content.
type ComponentFacts struct {
	// ScriptHash is the hash of the path and the Go script block, or empty when the file has
	// no Go script block.
	ScriptHash string

	// Phase1Digest digests the template inputs to type introspection, taken on the component
	// as virtualisation sees it (default functions and the facade import injected). When the
	// component does not parse it is "unparsable:" followed by the content hash.
	Phase1Digest string

	// InterfaceDigest digests the script without function bodies, or empty without a script
	// or when the component does not parse.
	InterfaceDigest string

	// ContentModulePath is the module a collection component sources its content from
	// (p-collection-source), or empty for other components and when the content does not
	// parse.
	ContentModulePath string

	// PKImports lists the .pk import paths of the Go script in source order.
	PKImports []string
}

// ParseStats counts the work of a component facts source.
type ParseStats struct {
	// ParsePKCalls is the number of ParsePK runs, cached or not.
	ParsePKCalls uint64

	// FactsComputed is the number of facts computed rather than served from the memo.
	FactsComputed uint64
}

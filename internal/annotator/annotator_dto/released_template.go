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

// ReleasedTemplate retains the facts other components need after the parsed template is
// released.
//
// Annotating this component again requires reparsing its source.
type ReleasedTemplate struct {
	// Refs lists the p-ref names the template declares.
	Refs []string

	// Modals lists the modal names the template declares.
	Modals []string

	// PartialNames lists the partial names the template declares.
	PartialNames []string

	// ModuleUses lists the distinct root and member names used by the template, in sorted
	// order.
	ModuleUses []TemplateModuleUse

	// HasDynamicRef is true when the template binds a p-ref at runtime.
	HasDynamicRef bool

	// HasDynamicModal is true when the template binds a modal name at runtime.
	HasDynamicModal bool

	// HasDynamicPartialName is true when the template binds a partial name at runtime.
	HasDynamicPartialName bool

	// HasClientRuntimeTriggers is true when the released template contained any construct
	// that activates the client runtime.
	HasClientRuntimeTriggers bool
}

// TemplateModuleUse is one use in a template of a member through an identifier, such as
// an import alias.
type TemplateModuleUse struct {
	// Root is the identifier the expression is rooted at.
	Root string

	// Member is the member accessed through the root, or empty for the root alone.
	Member string

	// IsCall is true when any use of the member calls it.
	IsCall bool
}

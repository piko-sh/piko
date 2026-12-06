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

package ast_adapters

import (
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/ast_schema_gen"
)

// directiveSlot identifies a directive field and how to read and store it.
type directiveSlot struct {
	// fetch reads the serialised directive out of the node buffer.
	fetch func(*ast_schema_gen.TemplateNodeFB, *ast_schema_gen.DirectiveFB) *ast_schema_gen.DirectiveFB

	// name identifies the field when a decode fails.
	name string

	// kind is the directive slot on the node that receives the directive.
	kind ast_domain.DirectiveType
}

var (
	// directiveSlots lists every directive stored as its own field on a template node. The
	// control-flow directives come first, then the ones that bind data or behaviour.
	directiveSlots = []directiveSlot{
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveIf,
			kind:  ast_domain.DirectiveIf,
			name:  "DirIf",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveElseIf,
			kind:  ast_domain.DirectiveElseIf,
			name:  "DirElseIf",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveElse,
			kind:  ast_domain.DirectiveElse,
			name:  "DirElse",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveFor,
			kind:  ast_domain.DirectiveFor,
			name:  "DirFor",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveShow,
			kind:  ast_domain.DirectiveShow,
			name:  "DirShow",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveKey,
			kind:  ast_domain.DirectiveKey,
			name:  "DirKey",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveMemo,
			kind:  ast_domain.DirectiveMemo,
			name:  "DirMemo",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveContext,
			kind:  ast_domain.DirectiveContext,
			name:  "DirContext",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveModel,
			kind:  ast_domain.DirectiveModel,
			name:  "DirModel",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveRef,
			kind:  ast_domain.DirectiveRef,
			name:  "DirRef",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveSlot,
			kind:  ast_domain.DirectiveSlot,
			name:  "DirSlot",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveClass,
			kind:  ast_domain.DirectiveClass,
			name:  "DirClass",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveStyle,
			kind:  ast_domain.DirectiveStyle,
			name:  "DirStyle",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveText,
			kind:  ast_domain.DirectiveText,
			name:  "DirText",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveHtml,
			kind:  ast_domain.DirectiveHTML,
			name:  "DirHTML",
		},
		{
			fetch: (*ast_schema_gen.TemplateNodeFB).DirectiveScaffold,
			kind:  ast_domain.DirectiveScaffold,
			name:  "DirScaffold",
		},
	}
)

// unpackTemplateNodeDirectives unpacks all distributed directive fields into the node.
//
// Takes fb (*ast_schema_gen.TemplateNodeFB) which provides the serialised template node
// data.
// Takes node (*ast_domain.TemplateNode) which receives the unpacked directives.
//
// Returns error when any directive fails to unpack.
func (d *decoder) unpackTemplateNodeDirectives(fb *ast_schema_gen.TemplateNodeFB, node *ast_domain.TemplateNode) error {
	for _, slot := range directiveSlots {
		directive, err := d.unpackDirective(slot.fetch(fb, &d.dirFB))
		if err != nil {
			return fmt.Errorf("unpacking %s: %w", slot.name, err)
		}
		node.SetDirective(slot.kind, directive)
	}
	return nil
}

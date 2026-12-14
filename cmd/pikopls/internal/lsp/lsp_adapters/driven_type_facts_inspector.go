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

package lsp_adapters

import (
	"context"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// preparedTypesHandle is the part of the annotator's type facts handle this adapter
// reads.
type preparedTypesHandle interface {
	// Prepared returns the prepared types behind the handle.
	//
	// Returns *inspector_domain.PreparedTypes which is the type build.
	Prepared() *inspector_domain.PreparedTypes
}

// typeFactsInspector implements lsp_domain.TypeFactsInspectorPort over the annotator's
// prepared type facts.
type typeFactsInspector struct{}

var (
	_ lsp_domain.TypeFactsInspectorPort = typeFactsInspector{}
)

// NewTypeFactsInspector creates an inspector for the prepared types of each analysis.
//
// Returns lsp_domain.TypeFactsInspectorPort which is stateless.
func NewTypeFactsInspector() lsp_domain.TypeFactsInspectorPort {
	return typeFactsInspector{}
}

// InspectorFor returns the type inspector over a result's type facts.
//
// Takes facts (annotator_dto.TypeFacts) which is the result's handle, or nil.
//
// Returns lsp_domain.TypeInspectorPort which queries those facts.
// Returns bool which is false when the handle is nil or not backed by prepared types.
func (typeFactsInspector) InspectorFor(facts annotator_dto.TypeFacts) (lsp_domain.TypeInspectorPort, bool) {
	prepared, ok := preparedTypesOf(facts)
	if !ok {
		return nil, false
	}
	return prepared.Querier(), true
}

// WorkspaceSymbols lists Go symbols in the user module and its local replacements.
//
// Takes facts (annotator_dto.TypeFacts) which is the result's handle, or nil.
//
// Returns []inspector_dto.WorkspaceSymbol which is empty for a nil or unknown handle.
// Returns error when the symbols could not be collected.
func (typeFactsInspector) WorkspaceSymbols(ctx context.Context, facts annotator_dto.TypeFacts) ([]inspector_dto.WorkspaceSymbol, error) {
	prepared, ok := preparedTypesOf(facts)
	if !ok {
		return nil, nil
	}
	return prepared.Querier().GetModuleSymbols(ctx)
}

// preparedTypesOf unwraps a type facts handle.
//
// Takes facts (annotator_dto.TypeFacts) which is the handle, or nil.
//
// Returns *inspector_domain.PreparedTypes which is the type build.
// Returns bool which is false for a nil or unknown handle.
func preparedTypesOf(facts annotator_dto.TypeFacts) (*inspector_domain.PreparedTypes, bool) {
	handle, ok := facts.(preparedTypesHandle)
	if !ok {
		return nil, false
	}
	prepared := handle.Prepared()
	return prepared, prepared != nil && prepared.Querier() != nil
}

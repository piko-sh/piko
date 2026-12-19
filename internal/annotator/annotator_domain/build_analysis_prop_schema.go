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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// propSchema is a component's valid props with the diagnostics found collecting them.
type propSchema struct {
	// err is the collection error, if any.
	err error

	// validProps maps prop names to their details and must remain read-only.
	validProps map[string]validPropInfo

	// diagnostics holds the prop definition diagnostics, replayed to each invoker.
	diagnostics []*ast_domain.Diagnostic
}

// validPropsFor collects a component's prop schema once per run.
//
// Each call reports the definition diagnostics, including cache hits. A nil receiver or
// component bypasses the cache.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component whose props are
// wanted.
// Takes inspector (TypeInspectorPort) which provides type lookup.
// Takes diagnosticsContext (*AnalysisContext) which receives the definition diagnostics.
//
// Returns map[string]validPropInfo which maps prop names to their details. Callers must
// not modify it.
// Returns error when prop collection fails.
func (a *buildAnalysisContext) validPropsFor(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	inspector TypeInspectorPort,
	diagnosticsContext *AnalysisContext,
) (map[string]validPropInfo, error) {
	if a == nil || vc == nil {
		return getValidPropsForComponent(ctx, vc, inspector, diagnosticsContext)
	}
	schema, computed, err := a.propSchemas.get(ctx, vc.HashedName, func() propSchema {
		return collectPropSchema(ctx, vc, inspector)
	})
	if computed {
		a.propSchemaComputations.Add(1)
	}
	if err != nil {
		return nil, err
	}
	for _, diagnostic := range schema.diagnostics {
		diagnosticsContext.addDiagnostic(diagnostic.Severity, diagnostic.Message, diagnostic.Expression,
			diagnostic.Location, nil, diagnostic.Code)
	}
	return schema.validProps, schema.err
}

// collectPropSchema collects a component's props into a scratch context so the
// diagnostics can be replayed to each invoker.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component.
// Takes inspector (TypeInspectorPort) which provides type lookup.
//
// Returns propSchema which holds the props, diagnostics and error.
func collectPropSchema(ctx context.Context, vc *annotator_dto.VirtualComponent, inspector TypeInspectorPort) propSchema {
	var diagnostics []*ast_domain.Diagnostic
	validProps, err := getValidPropsForComponent(ctx, vc, inspector, NewRootAnalysisContext(&diagnostics, "", "", "", ""))
	return propSchema{err: err, validProps: validProps, diagnostics: diagnostics}
}

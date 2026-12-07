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

package templater_adapters

import (
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

// releaseOrHold releases parsed request data or transfers it to a compiled body.
//
// A tree no longer needs the request data after BuildAST. A compiled body keeps the data
// until PutTree releases the template. A failed transfer releases the data and drops the
// template before the body can run.
//
// Takes ast (*ast_domain.TemplateAST) which is the built template, or nil.
// Takes requestData (*templater_dto.RequestData) which is the parsed request data.
//
// Returns error which wraps a failed transfer. The body must not be rendered after an
// error.
func releaseOrHold(ast *ast_domain.TemplateAST, requestData *templater_dto.RequestData) error {
	if ast == nil || ast.DirectBody == nil {
		requestData.Release()
		return nil
	}
	if err := ast.HoldUntilRelease(requestData); err != nil {
		releaseUnrendered(ast)
		requestData.Release()
		return fmt.Errorf("holding request data for the compiled body: %w", err)
	}
	return nil
}

// releaseUnrendered releases a template the runner drops without returning it, so a
// compiled DirectBody's held request data goes back to its pool. A tree without a
// DirectBody is left as it is.
//
// Takes ast (*ast_domain.TemplateAST) which is the dropped template, or nil.
func releaseUnrendered(ast *ast_domain.TemplateAST) {
	if ast != nil && ast.DirectBody != nil {
		ast_domain.PutTree(ast)
	}
}

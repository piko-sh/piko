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

package driven_code_emitter_go_stream

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitStreamBody_EveryLoopIterationChecksTheBodyCap(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpForBegin, MetaIndex: 1},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "cell"}},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpForEnd},
		},
		ForMetas: []midend_dto.StreamForMeta{
			{Iterable: &ast_domain.Identifier{Name: "rows"}, ItemVar: "row"},
			{Iterable: &ast_domain.MemberExpression{Base: &ast_domain.Identifier{Name: "row"}, Property: &ast_domain.Identifier{Name: "Cells"}}, ItemVar: "cell"},
		},
	}

	output, err := NewStreamEmitter().EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Request: generator_dto.GenerateRequest{PackageName: "page_nested_loops"},
	}))
	require.NoError(t, err)

	source := renderDeclsSource(t, output.Decls)
	maxBodyBytes := defaultEmitContextVarName + ".MaxBodyBytes"
	guard := "if " + maxBodyBytes + " > 0 && len(" + localBufVarName + ") > " + maxBodyBytes + " {\n"
	assert.Equal(t, 2, strings.Count(source, guard), "each loop opens its iterations with the body cap check:\n%s", source)
}

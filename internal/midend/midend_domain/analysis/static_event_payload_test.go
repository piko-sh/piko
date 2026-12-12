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

package analysis

import (
	"encoding/base64"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

func TestStaticEventPayload(t *testing.T) {
	t.Parallel()

	directive := &ast_domain.Directive{
		Type:          ast_domain.DirectiveOn,
		Modifier:      ActionModifierName,
		IsStaticEvent: true,
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "save"},
			Args: []ast_domain.Expression{
				&ast_domain.Identifier{Name: "$event"},
				&ast_domain.StringLiteral{Value: "café"},
				&ast_domain.IntegerLiteral{Value: 42},
				&ast_domain.BooleanLiteral{Value: true},
				&ast_domain.ObjectLiteral{Pairs: map[string]ast_domain.Expression{
					"b": &ast_domain.IntegerLiteral{Value: 2},
					"a": &ast_domain.ArrayLiteral{Elements: []ast_domain.Expression{&ast_domain.StringLiteral{Value: "x"}}},
				}},
			},
		},
	}

	assert.True(t, hasStaticEventPayload(directive))
	encoded := encodeStaticEventPayload(directive)
	require.NotEmpty(t, encoded)
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	assert.Equal(t, `{"f":"save","a":[{"t":"e"},{"t":"s","v":"caf\u00e9"},{"t":"s","v":42},{"t":"s","v":true},{"t":"s","v":{"a":["x"],"b":2}}]}`, string(decoded))

	emptyEncoded := EncodeStaticActionPayload(pagecontract_dto.ActionPayload{Function: "ping", Args: []pagecontract_dto.ActionArgument{}})
	emptyDecoded, err := base64.RawURLEncoding.DecodeString(emptyEncoded)
	require.NoError(t, err)
	assert.Equal(t, `{"f":"ping","a":[]}`, string(emptyDecoded))

	assert.Equal(t, "p-on:click", BuildEventAttributeName("p-on:", "click", nil))
	assert.Equal(t, "p-on:click.prevent", BuildEventAttributeName("p-on:", "click", []string{"prevent"}))
	assert.Equal(t, "p-on:click.prevent.stop", BuildEventAttributeName("p-on:", "click", []string{"prevent", "stop"}))
	assert.Equal(t, "p-event:save.once.capture.passive", BuildEventAttributeName("p-event:", "save", []string{"once", "capture", "passive"}))
}

func TestStaticEventPayload_EscapesControlCharsAndSurrogates(t *testing.T) {
	t.Parallel()

	encoded := EncodeStaticActionPayload(pagecontract_dto.ActionPayload{
		Function: "fn",
		Args: []pagecontract_dto.ActionArgument{
			{Type: StaticArgumentType, Value: "\"\\\n\r\t\b\f\x01😀"},
			{Type: StaticArgumentType, Value: nil},
		},
	})
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	assert.Equal(t, `{"f":"fn","a":[{"t":"s","v":"\"\\\n\r\t\b\f\u0001\ud83d\ude00"},{"t":"s"}]}`, string(decoded))

	nilArgsEncoded := EncodeStaticActionPayload(pagecontract_dto.ActionPayload{Function: "f", Args: nil})
	nilArgsDecoded, err := base64.RawURLEncoding.DecodeString(nilArgsEncoded)
	require.NoError(t, err)
	assert.Equal(t, `{"f":"f","a":null}`, string(nilArgsDecoded))
}

func TestStaticEventPayload_DepthCapAndNonFiniteFloats(t *testing.T) {
	t.Parallel()

	t.Run("rejects NaN and Inf float literals", func(t *testing.T) {
		t.Parallel()

		for _, badValue := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			directive := &ast_domain.Directive{
				Type:     ast_domain.DirectiveOn,
				Modifier: ActionModifierName,
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.Identifier{Name: "save"},
					Args:   []ast_domain.Expression{&ast_domain.FloatLiteral{Value: badValue}},
				},
			}
			assert.Empty(t, encodeStaticEventPayload(directive), "non-finite float %v must not encode as static JSON", badValue)
		}

		nestedDirective := &ast_domain.Directive{
			Type:     ast_domain.DirectiveOn,
			Modifier: ActionModifierName,
			Expression: &ast_domain.CallExpression{
				Callee: &ast_domain.Identifier{Name: "save"},
				Args: []ast_domain.Expression{
					&ast_domain.ObjectLiteral{Pairs: map[string]ast_domain.Expression{
						"x": &ast_domain.FloatLiteral{Value: math.NaN()},
					}},
				},
			},
		}
		assert.Empty(t, encodeStaticEventPayload(nestedDirective))

		encoded := EncodeStaticActionPayload(pagecontract_dto.ActionPayload{
			Function: "fn",
			Args:     []pagecontract_dto.ActionArgument{{Type: StaticArgumentType, Value: math.NaN()}},
		})
		decoded, err := base64.RawURLEncoding.DecodeString(encoded)
		require.NoError(t, err)
		assert.Equal(t, `{"f":"fn","a":[{"t":"s","v":null}]}`, string(decoded))
	})

	t.Run("accepts nested arrays up to MaxActionPayloadDepth and rejects one more", func(t *testing.T) {
		t.Parallel()

		nestedDirective := func(levels int) *ast_domain.Directive {
			var expression ast_domain.Expression = &ast_domain.IntegerLiteral{Value: 1}
			for range levels {
				expression = &ast_domain.ArrayLiteral{Elements: []ast_domain.Expression{expression}}
			}
			return &ast_domain.Directive{
				Type:     ast_domain.DirectiveOn,
				Modifier: ActionModifierName,
				Expression: &ast_domain.CallExpression{
					Callee: &ast_domain.Identifier{Name: "deep"},
					Args:   []ast_domain.Expression{expression},
				},
			}
		}

		atLimit := encodeStaticEventPayload(nestedDirective(ast_domain.MaxActionPayloadDepth))
		require.NotEmpty(t, atLimit, "a literal the runtime encoder writes in full is static")
		decoded, err := base64.RawURLEncoding.DecodeString(atLimit)
		require.NoError(t, err)
		assert.Contains(t, string(decoded), strings.Repeat("[", ast_domain.MaxActionPayloadDepth)+"1")

		assert.Empty(t, encodeStaticEventPayload(nestedDirective(ast_domain.MaxActionPayloadDepth+1)))
	})
}

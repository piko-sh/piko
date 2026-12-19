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
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/pwkvalue"
	"piko.sh/piko/internal/testutil/allocbudget"
)

var (
	encodeAllocationBudgets = [...]float64{2, 8, 8}
)

func TestEncodeAST_WarmEncodeAllocatesOnlyFrameAndMaps(t *testing.T) {
	picked, _ := benchmarkFrames(t)
	for index, frame := range picked {
		t.Run(benchmarkSizeNames[index], func(t *testing.T) {
			allocbudget.Assert(t, allocbudget.Budget{Allocs: encodeAllocationBudgets[index], Runs: 50}, func() {
				if _, err := EncodeAST(frame.template); err != nil {
					require.NoError(t, err)
				}
			})
		})
	}
}

func TestEncodeAST_ConcurrentEncodesMatchSerial(t *testing.T) {
	_, all := benchmarkFrames(t)
	const goroutines = 8
	var group sync.WaitGroup
	failures := make(chan string, goroutines*len(all))
	for range goroutines {
		group.Go(func() {
			for _, frame := range all {
				encoded, err := EncodeAST(frame.template)
				if err != nil || !bytes.Equal(encoded, frame.frame) {
					failures <- frame.name
				}
			}
		})
	}
	group.Wait()
	close(failures)
	for name := range failures {
		require.Failf(t, "concurrent encode differs from the serial encode", "template %s", name)
	}
}

func TestEncodeDecodeAST_EmptyAST(t *testing.T) {
	t.Run("nil AST encodes to valid bytes with schema hash", func(t *testing.T) {
		encoded, err := EncodeAST(nil)
		require.NoError(t, err)

		assert.NotEmpty(t, encoded)
	})

	t.Run("empty AST with no root nodes", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{},
		}

		encoded, err := EncodeAST(original)
		require.NoError(t, err)
		require.NotEmpty(t, encoded)

		decoded, err := DecodeAST(t.Context(), encoded)
		require.NoError(t, err)
		require.NotNil(t, decoded)
		assert.Empty(t, decoded.RootNodes)
	})
}

func TestEncodeDecodeAST_BasicFields(t *testing.T) {
	t.Run("SourcePath is preserved", func(t *testing.T) {
		sourcePath := "/path/to/template.pk"
		original := &ast_domain.TemplateAST{
			SourcePath: &sourcePath,
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.SourcePath)
		assert.Equal(t, sourcePath, *decoded.SourcePath)
	})

	t.Run("Tidied flag is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			Tidied: true,
		}

		decoded := mustRoundTrip(t, original)
		assert.True(t, decoded.Tidied)
	})

	t.Run("ExpiresAtUnixNano is preserved", func(t *testing.T) {
		expiresAt := int64(1234567890123456789)
		original := &ast_domain.TemplateAST{
			ExpiresAtUnixNano: &expiresAt,
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.ExpiresAtUnixNano)
		assert.Equal(t, expiresAt, *decoded.ExpiresAtUnixNano)
	})

	t.Run("Metadata is preserved", func(t *testing.T) {
		metadata := []byte{0x00, 0xff, 't', 'i', 't', 'l', 'e'}
		original := &ast_domain.TemplateAST{
			Metadata: metadata,
		}

		decoded := mustRoundTrip(t, original)

		assert.Equal(t, metadata, decoded.Metadata)
	})

	t.Run("SourceSize is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			SourceSize: 12345,
		}

		decoded := mustRoundTrip(t, original)
		assert.Equal(t, int64(12345), decoded.SourceSize)
	})
}

func TestDecodeAST_EmptyData(t *testing.T) {
	t.Run("empty byte slice returns error", func(t *testing.T) {
		_, err := DecodeAST(t.Context(), []byte{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot decode empty byte slice")
	})

	t.Run("nil byte slice returns error", func(t *testing.T) {
		_, err := DecodeAST(t.Context(), nil)
		require.Error(t, err)
	})
}

func TestEncodeDecodeAST_NodeTypes(t *testing.T) {
	testCases := []struct {
		name     string
		tagName  string
		nodeType ast_domain.NodeType
	}{
		{name: "element node", nodeType: ast_domain.NodeElement, tagName: "div"},
		{name: "text node", nodeType: ast_domain.NodeText, tagName: ""},
		{name: "comment node", nodeType: ast_domain.NodeComment, tagName: ""},
		{name: "fragment node", nodeType: ast_domain.NodeFragment, tagName: ""},
		{name: "raw HTML node", nodeType: ast_domain.NodeRawHTML, tagName: ""},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			original := &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: tc.nodeType,
						TagName:  tc.tagName,
					},
				},
			}

			decoded := mustRoundTrip(t, original)

			require.Len(t, decoded.RootNodes, 1)
			assert.Equal(t, tc.nodeType, decoded.RootNodes[0].NodeType)
			assert.Equal(t, tc.tagName, decoded.RootNodes[0].TagName)
		})
	}
}

func TestEncodeDecodeAST_NestedChildren(t *testing.T) {
	t.Run("single level of children", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Children: []*ast_domain.TemplateNode{
						{NodeType: ast_domain.NodeElement, TagName: "span"},
						{NodeType: ast_domain.NodeText, TextContent: "Hello"},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes, 1)
		require.Len(t, decoded.RootNodes[0].Children, 2)
		assert.Equal(t, "span", decoded.RootNodes[0].Children[0].TagName)
		assert.Equal(t, "Hello", decoded.RootNodes[0].Children[1].TextContent)
	})

	t.Run("deeply nested children", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Children: []*ast_domain.TemplateNode{
						{
							NodeType: ast_domain.NodeElement,
							TagName:  "section",
							Children: []*ast_domain.TemplateNode{
								{
									NodeType: ast_domain.NodeElement,
									TagName:  "article",
									Children: []*ast_domain.TemplateNode{
										{NodeType: ast_domain.NodeText, TextContent: "Deep content"},
									},
								},
							},
						},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes, 1)
		div := decoded.RootNodes[0]
		require.Len(t, div.Children, 1)

		section := div.Children[0]
		assert.Equal(t, "section", section.TagName)
		require.Len(t, section.Children, 1)

		article := section.Children[0]
		assert.Equal(t, "article", article.TagName)
		require.Len(t, article.Children, 1)

		text := article.Children[0]
		assert.Equal(t, "Deep content", text.TextContent)
	})
}

func TestEncodeDecodeAST_HTMLAttributes(t *testing.T) {
	t.Run("single attribute", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Attributes: []ast_domain.HTMLAttribute{
						{Name: "id", Value: "my-div"},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].Attributes, 1)
		attr := decoded.RootNodes[0].Attributes[0]
		assert.Equal(t, "id", attr.Name)
		assert.Equal(t, "my-div", attr.Value)
	})

	t.Run("multiple attributes", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "input",
					Attributes: []ast_domain.HTMLAttribute{
						{Name: "type", Value: "text"},
						{Name: "name", Value: "username"},
						{Name: "placeholder", Value: "Enter username"},
						{Name: "disabled", Value: ""},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].Attributes, 4)
		attrs := decoded.RootNodes[0].Attributes
		assert.Equal(t, "type", attrs[0].Name)
		assert.Equal(t, "text", attrs[0].Value)
		assert.Equal(t, "disabled", attrs[3].Name)
		assert.Equal(t, "", attrs[3].Value)
	})

	t.Run("attribute with location data", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Attributes: []ast_domain.HTMLAttribute{
						{
							Name:  "class",
							Value: "container",
							Location: ast_domain.Location{
								Line:   5,
								Column: 10,
							},
							NameLocation: ast_domain.Location{
								Line:   5,
								Column: 10,
							},
							AttributeRange: ast_domain.Range{
								Start: ast_domain.Location{Line: 5, Column: 10},
								End:   ast_domain.Location{Line: 5, Column: 27},
							},
						},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		attr := decoded.RootNodes[0].Attributes[0]
		assert.Equal(t, int32(5), attr.Location.Line)
		assert.Equal(t, int32(10), attr.Location.Column)
	})
}

func TestEncodeDecodeAST_DynamicAttributes(t *testing.T) {
	t.Run("dynamic attribute with expression", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDynamicAttributes([]ast_domain.DynamicAttribute{
					{
						Name:          "class",
						RawExpression: "isActive ? 'active' : 'inactive'",
						Expression: &ast_domain.TernaryExpression{
							Condition:  &ast_domain.Identifier{Name: "isActive"},
							Consequent: &ast_domain.StringLiteral{Value: "active"},
							Alternate:  &ast_domain.StringLiteral{Value: "inactive"},
						},
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].DynamicAttributes(), 1)
		dynAttr := decoded.RootNodes[0].DynamicAttributes()[0]
		assert.Equal(t, "class", dynAttr.Name)
		assert.Equal(t, "isActive ? 'active' : 'inactive'", dynAttr.RawExpression)
		require.NotNil(t, dynAttr.Expression)

		ternary, ok := dynAttr.Expression.(*ast_domain.TernaryExpression)
		require.True(t, ok, "expected TernaryExpr")
		assert.NotNil(t, ternary.Condition)
		assert.NotNil(t, ternary.Consequent)
		assert.NotNil(t, ternary.Alternate)
	})
}

func TestEncodeDecodeAST_DirectWriterPartTypes(t *testing.T) {
	makeWriter := func(name string, build func(dw *ast_domain.DirectWriter)) *ast_domain.DirectWriter {
		dw := ast_domain.GetDirectWriter()
		dw.SetName(name)
		build(dw)
		return dw
	}

	original := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
				AttributeWriters: []*ast_domain.DirectWriter{
					makeWriter("data-string", func(dw *ast_domain.DirectWriter) { dw.AppendString("hello") }),
					makeWriter("data-escape", func(dw *ast_domain.DirectWriter) { dw.AppendEscapeString(`a<b>&"'`) }),
					makeWriter("data-int", func(dw *ast_domain.DirectWriter) { dw.AppendInt(-42) }),
					makeWriter("data-uint", func(dw *ast_domain.DirectWriter) { dw.AppendUint(99) }),
					makeWriter("data-float", func(dw *ast_domain.DirectWriter) { dw.AppendFloat(3.5) }),
					makeWriter("data-bool", func(dw *ast_domain.DirectWriter) { dw.AppendBool(true) }),
					makeWriter("data-fnvfloat", func(dw *ast_domain.DirectWriter) { dw.AppendFNVFloat(0.30000000000000004) }),
					makeWriter("style", func(dw *ast_domain.DirectWriter) {
						dw.AppendEscapeBytes([]byte(`background:radial-gradient(circle, #fff, #abc)`))
					}),
					makeWriter("data-bytes", func(dw *ast_domain.DirectWriter) { dw.AppendBytes([]byte("rawbytes")) }),
					makeWriter("data-fnvstring", func(dw *ast_domain.DirectWriter) { dw.AppendFNVString("some-key-value") }),
					makeWriter("p-key", func(dw *ast_domain.DirectWriter) {
						dw.AppendString("r")
						dw.AppendInt(3)
						dw.AppendFNVString("variant")
					}),
				},
			},
		},
	}

	writers := original.RootNodes[0].AttributeWriters
	want := make([]string, len(writers))
	for i, w := range writers {
		want[i] = w.Name + "=" + w.String()
	}

	decoded := mustRoundTrip(t, original)

	gotWriters := decoded.RootNodes[0].AttributeWriters
	require.Len(t, gotWriters, len(want))
	for i, w := range gotWriters {
		assert.Equal(t, want[i], w.Name+"="+w.String(), "writer %d (%s) did not round-trip", i, w.Name)
	}
}

func TestEncodeAST_RefusesArbitraryValueParts(t *testing.T) {
	testCases := []struct {
		build func(dw *ast_domain.DirectWriter)
		name  string
	}{
		{name: "AppendAny", build: func(dw *ast_domain.DirectWriter) { dw.AppendAny(struct{ X int }{X: 1}) }},
		{name: "AppendFNVAny", build: func(dw *ast_domain.DirectWriter) { dw.AppendFNVAny(struct{ X int }{X: 1}) }},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dw := ast_domain.GetDirectWriter()
			dw.SetName("data-any")
			tc.build(dw)
			original := &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{NodeType: ast_domain.NodeElement, TagName: "div", AttributeWriters: []*ast_domain.DirectWriter{dw}},
				},
			}
			_, err := EncodeAST(original)
			require.ErrorIs(t, err, errUnserialisableWriterPart)
		})
	}
}

func TestEncodeDecodeAST_ControlFlowDirectives(t *testing.T) {
	t.Run("p-if directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
					Type:          ast_domain.DirectiveIf,
					RawExpression: "isVisible",
					Expression:    &ast_domain.Identifier{Name: "isVisible"},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveIf))
		assert.Equal(t, ast_domain.DirectiveIf, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveIf).Type)
		assert.Equal(t, "isVisible", decoded.RootNodes[0].GetDirective(ast_domain.DirectiveIf).RawExpression)
	})

	t.Run("p-for directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "li",
				}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
					Type:          ast_domain.DirectiveFor,
					RawExpression: "item in items",
					Arg:           "item",
					Expression:    &ast_domain.Identifier{Name: "items"},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveFor))
		dirFor := decoded.RootNodes[0].GetDirective(ast_domain.DirectiveFor)
		assert.Equal(t, ast_domain.DirectiveFor, dirFor.Type)
		assert.Equal(t, "item", dirFor.Arg)
		assert.Equal(t, "item in items", dirFor.RawExpression)
	})

	t.Run("p-else-if directive with chain key", func(t *testing.T) {
		chainKey := &ast_domain.StringLiteral{Value: "chain-1"}
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
					Type:          ast_domain.DirectiveElseIf,
					RawExpression: "count > 5",
					ChainKey:      chainKey,
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveElseIf))
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveElseIf).ChainKey)
	})

	t.Run("p-else directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
					Type: ast_domain.DirectiveElse,
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveElse))
		assert.Equal(t, ast_domain.DirectiveElse, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveElse).Type)
	})
}

func TestEncodeDecodeAST_ContentDirectives(t *testing.T) {
	t.Run("p-text directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "span",
				}).SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
					Type:          ast_domain.DirectiveText,
					RawExpression: "message",
					Expression:    &ast_domain.Identifier{Name: "message"},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveText))
		assert.Equal(t, ast_domain.DirectiveText, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveText).Type)
	})

	t.Run("p-html directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveHTML, &ast_domain.Directive{
					Type:          ast_domain.DirectiveHTML,
					RawExpression: "rawContent",
					Expression:    &ast_domain.Identifier{Name: "rawContent"},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveHTML))
		assert.Equal(t, ast_domain.DirectiveHTML, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveHTML).Type)
	})

	t.Run("p-class directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
					Type:          ast_domain.DirectiveClass,
					RawExpression: "{ active: isActive }",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveClass))
		assert.Equal(t, ast_domain.DirectiveClass, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveClass).Type)
	})

	t.Run("p-style directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
					Type:          ast_domain.DirectiveStyle,
					RawExpression: "{ color: textColor }",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveStyle))
		assert.Equal(t, ast_domain.DirectiveStyle, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveStyle).Type)
	})
}

func TestEncodeDecodeAST_OtherDirectives(t *testing.T) {
	t.Run("p-show directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
					Type:          ast_domain.DirectiveShow,
					RawExpression: "isVisible",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveShow))
	})

	t.Run("p-model directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "input",
				}).SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{
					Type:          ast_domain.DirectiveModel,
					RawExpression: "username",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveModel))
	})

	t.Run("p-ref directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{
					Type: ast_domain.DirectiveRef,
					Arg:  "myDiv",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveRef))
		assert.Equal(t, "myDiv", decoded.RootNodes[0].GetDirective(ast_domain.DirectiveRef).Arg)
	})

	t.Run("p-slot directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "template",
				}).SetDirective(ast_domain.DirectiveSlot, &ast_domain.Directive{
					Type: ast_domain.DirectiveSlot,
					Arg:  "header",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveSlot))
		assert.Equal(t, "header", decoded.RootNodes[0].GetDirective(ast_domain.DirectiveSlot).Arg)
	})

	t.Run("p-key directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "li",
				}).SetDirective(ast_domain.DirectiveKey, &ast_domain.Directive{
					Type:          ast_domain.DirectiveKey,
					RawExpression: "item.id",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveKey))
	})

	t.Run("p-context directive", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirective(ast_domain.DirectiveContext, &ast_domain.Directive{
					Type:          ast_domain.DirectiveContext,
					RawExpression: "'my-context'",
				}),
			},
		}

		decoded := mustRoundTrip(t, original)
		require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveContext))
	})

}

func TestEncodeDecodeAST_TextContent(t *testing.T) {
	t.Run("simple text content", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:    ast_domain.NodeText,
					TextContent: "Hello, World!",
				},
			},
		}

		decoded := mustRoundTrip(t, original)
		assert.Equal(t, "Hello, World!", decoded.RootNodes[0].TextContent)
	})

	t.Run("text with special characters", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:    ast_domain.NodeText,
					TextContent: "<script>alert('XSS')</script> & \"quotes\" 'apostrophes'",
				},
			},
		}

		decoded := mustRoundTrip(t, original)
		assert.Equal(t, "<script>alert('XSS')</script> & \"quotes\" 'apostrophes'", decoded.RootNodes[0].TextContent)
	})

	t.Run("innerHTML is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:  ast_domain.NodeElement,
					TagName:   "div",
					InnerHTML: "<strong>Bold</strong> text",
				},
			},
		}

		decoded := mustRoundTrip(t, original)
		assert.Equal(t, "<strong>Bold</strong> text", decoded.RootNodes[0].InnerHTML)
	})
}

func TestEncodeDecodeAST_RichText(t *testing.T) {
	t.Run("rich text with literal part", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "p",
				}).SetRichText([]ast_domain.TextPart{
					{
						IsLiteral: true,
						Literal:   "Hello, ",
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].RichText(), 1)
		assert.True(t, decoded.RootNodes[0].RichText()[0].IsLiteral)
		assert.Equal(t, "Hello, ", decoded.RootNodes[0].RichText()[0].Literal)
	})

	t.Run("rich text with expression part", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "p",
				}).SetRichText([]ast_domain.TextPart{
					{
						IsLiteral:     false,
						RawExpression: "name",
						Expression:    &ast_domain.Identifier{Name: "name"},
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].RichText(), 1)
		part := decoded.RootNodes[0].RichText()[0]
		assert.False(t, part.IsLiteral)
		assert.Equal(t, "name", part.RawExpression)
		require.NotNil(t, part.Expression)
	})

	t.Run("mixed rich text parts", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "p",
				}).SetRichText([]ast_domain.TextPart{
					{IsLiteral: true, Literal: "Hello, "},
					{IsLiteral: false, RawExpression: "name", Expression: &ast_domain.Identifier{Name: "name"}},
					{IsLiteral: true, Literal: "! You have "},
					{IsLiteral: false, RawExpression: "count", Expression: &ast_domain.Identifier{Name: "count"}},
					{IsLiteral: true, Literal: " messages."},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].RichText(), 5)
		assert.True(t, decoded.RootNodes[0].RichText()[0].IsLiteral)
		assert.False(t, decoded.RootNodes[0].RichText()[1].IsLiteral)
		assert.True(t, decoded.RootNodes[0].RichText()[2].IsLiteral)
		assert.False(t, decoded.RootNodes[0].RichText()[3].IsLiteral)
		assert.True(t, decoded.RootNodes[0].RichText()[4].IsLiteral)
	})
}

func TestEncodeDecodeAST_EventMaps(t *testing.T) {
	t.Run("OnEvents map", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "button",
				}).SetOnEvents(map[string][]ast_domain.Directive{
					"click": {
						{Type: ast_domain.DirectiveOn, Arg: "click", RawExpression: "handleClick"},
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].OnEvents())
		require.Contains(t, decoded.RootNodes[0].OnEvents(), "click")
		require.Len(t, decoded.RootNodes[0].OnEvents()["click"], 1)
		assert.Equal(t, "handleClick", decoded.RootNodes[0].OnEvents()["click"][0].RawExpression)
	})

	t.Run("CustomEvents map", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "my-component",
				}).SetCustomEvents(map[string][]ast_domain.Directive{
					"update": {
						{Type: ast_domain.DirectiveEvent, Arg: "update", RawExpression: "onUpdate"},
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].CustomEvents())
		require.Contains(t, decoded.RootNodes[0].CustomEvents(), "update")
		require.Len(t, decoded.RootNodes[0].CustomEvents()["update"], 1)
	})

	t.Run("Binds map", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetBinds(map[string]*ast_domain.Directive{
					"title": {
						Type:          ast_domain.DirectiveBind,
						Arg:           "title",
						RawExpression: "tooltipText",
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.RootNodes[0].Binds())
		require.Contains(t, decoded.RootNodes[0].Binds(), "title")
		assert.Equal(t, "tooltipText", decoded.RootNodes[0].Binds()["title"].RawExpression)
	})
}

func TestEncodeDecodeAST_LocationData(t *testing.T) {
	t.Run("node location is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Location: ast_domain.Location{
						Line:   10,
						Column: 5,
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		loc := decoded.RootNodes[0].Location
		assert.Equal(t, int32(10), loc.Line)
		assert.Equal(t, int32(5), loc.Column)
	})

	t.Run("node range is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					NodeRange: ast_domain.Range{
						Start: ast_domain.Location{Line: 10, Column: 1},
						End:   ast_domain.Location{Line: 15, Column: 6},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		nodeRange := decoded.RootNodes[0].NodeRange
		assert.Equal(t, int32(10), nodeRange.Start.Line)
		assert.Equal(t, int32(1), nodeRange.Start.Column)
		assert.Equal(t, int32(15), nodeRange.End.Line)
		assert.Equal(t, int32(6), nodeRange.End.Column)
	})

	t.Run("opening and closing tag ranges", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					OpeningTagRange: ast_domain.Range{
						Start: ast_domain.Location{Line: 1, Column: 1},
						End:   ast_domain.Location{Line: 1, Column: 5},
					},
					ClosingTagRange: ast_domain.Range{
						Start: ast_domain.Location{Line: 3, Column: 1},
						End:   ast_domain.Location{Line: 3, Column: 6},
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		assert.Equal(t, int32(1), decoded.RootNodes[0].OpeningTagRange.Start.Line)
		assert.Equal(t, int32(3), decoded.RootNodes[0].ClosingTagRange.Start.Line)
	})
}

func TestEncodeDecodeAST_Diagnostics(t *testing.T) {
	t.Run("AST-level diagnostics", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			Diagnostics: []*ast_domain.Diagnostic{
				{
					Message:  "Missing closing tag",
					Severity: ast_domain.Error,
					Location: ast_domain.Location{Line: 10, Column: 1},
				},
				{
					Message:  "Deprecated directive",
					Severity: ast_domain.Warning,
					Location: ast_domain.Location{Line: 5, Column: 3},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.Diagnostics, 2)
		assert.Equal(t, "Missing closing tag", decoded.Diagnostics[0].Message)
		assert.Equal(t, ast_domain.Error, decoded.Diagnostics[0].Severity)
		assert.Equal(t, "Deprecated directive", decoded.Diagnostics[1].Message)
		assert.Equal(t, ast_domain.Warning, decoded.Diagnostics[1].Severity)
	})

	t.Run("node-level diagnostics", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDiagnostics([]*ast_domain.Diagnostic{
					{
						Message:  "Invalid attribute",
						Severity: ast_domain.Error,
					},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].Diagnostics(), 1)
		assert.Equal(t, "Invalid attribute", decoded.RootNodes[0].Diagnostics()[0].Message)
	})
}

func TestEncodeDecodeAST_OtherProperties(t *testing.T) {
	t.Run("IsContentEditable is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:          ast_domain.NodeElement,
					TagName:           "div",
					IsContentEditable: true,
				},
			},
		}

		decoded := mustRoundTrip(t, original)
		assert.True(t, decoded.RootNodes[0].IsContentEditable)
	})

	t.Run("PreferredFormat is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:        ast_domain.NodeElement,
					TagName:         "div",
					PreferredFormat: ast_domain.FormatInline,
				},
			},
		}

		decoded := mustRoundTrip(t, original)
		assert.Equal(t, ast_domain.FormatInline, decoded.RootNodes[0].PreferredFormat)
	})

	t.Run("Directives slice is preserved", func(t *testing.T) {
		original := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
				}).SetDirectives([]ast_domain.Directive{
					{Type: ast_domain.DirectiveIf, RawExpression: "cond1"},
					{Type: ast_domain.DirectiveShow, RawExpression: "cond2"},
				}),
			},
		}

		decoded := mustRoundTrip(t, original)

		require.Len(t, decoded.RootNodes[0].Directives(), 2)
		assert.Equal(t, ast_domain.DirectiveIf, decoded.RootNodes[0].Directives()[0].Type)
		assert.Equal(t, ast_domain.DirectiveShow, decoded.RootNodes[0].Directives()[1].Type)
	})
}

func TestEncodeDecodeAST_ComplexTemplate(t *testing.T) {
	t.Run("complex nested template with multiple features", func(t *testing.T) {
		sourcePath := "/path/to/complex.pk"
		metadata := []byte("title: Complex Page")

		original := &ast_domain.TemplateAST{
			SourcePath: &sourcePath,
			Metadata:   metadata,
			Tidied:     true,
			SourceSize: 5000,
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Attributes: []ast_domain.HTMLAttribute{
						{Name: "class", Value: "container"},
					},
					Children: []*ast_domain.TemplateNode{
						(&ast_domain.TemplateNode{
							NodeType: ast_domain.NodeElement,
							TagName:  "h1",
						}).SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{
							Type:          ast_domain.DirectiveText,
							RawExpression: "title",
						}),
						{
							NodeType: ast_domain.NodeElement,
							TagName:  "ul",
							Children: []*ast_domain.TemplateNode{
								(&ast_domain.TemplateNode{
									NodeType: ast_domain.NodeElement,
									TagName:  "li",
								}).SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
									Type:          ast_domain.DirectiveFor,
									Arg:           "item",
									RawExpression: "item in items",
								}).SetDirective(ast_domain.DirectiveKey, &ast_domain.Directive{
									Type:          ast_domain.DirectiveKey,
									RawExpression: "item.id",
								}).SetRichText([]ast_domain.TextPart{
									{IsLiteral: false, RawExpression: "item.name"},
								}),
							},
						},
						(&ast_domain.TemplateNode{
							NodeType: ast_domain.NodeElement,
							TagName:  "button",
							Children: []*ast_domain.TemplateNode{
								{NodeType: ast_domain.NodeText, TextContent: "Click me"},
							},
						}).SetOnEvents(map[string][]ast_domain.Directive{
							"click": {{Type: ast_domain.DirectiveOn, RawExpression: "handleClick"}},
						}),
					},
				},
			},
		}

		decoded := mustRoundTrip(t, original)

		require.NotNil(t, decoded.SourcePath)
		assert.Equal(t, sourcePath, *decoded.SourcePath)
		assert.Equal(t, metadata, decoded.Metadata)
		assert.True(t, decoded.Tidied)
		assert.Equal(t, int64(5000), decoded.SourceSize)

		require.Len(t, decoded.RootNodes, 1)
		container := decoded.RootNodes[0]
		assert.Equal(t, "div", container.TagName)
		require.Len(t, container.Attributes, 1)
		assert.Equal(t, "container", container.Attributes[0].Value)

		require.Len(t, container.Children, 3)

		h1 := container.Children[0]
		assert.Equal(t, "h1", h1.TagName)
		require.NotNil(t, h1.GetDirective(ast_domain.DirectiveText))

		ul := container.Children[1]
		assert.Equal(t, "ul", ul.TagName)
		require.Len(t, ul.Children, 1)
		li := ul.Children[0]
		assert.Equal(t, "li", li.TagName)
		require.NotNil(t, li.GetDirective(ast_domain.DirectiveFor))
		require.NotNil(t, li.GetDirective(ast_domain.DirectiveKey))

		button := container.Children[2]
		assert.Equal(t, "button", button.TagName)
		require.NotNil(t, button.OnEvents())
		require.Contains(t, button.OnEvents(), "click")
	})
}

func mustRoundTrip(t *testing.T, original *ast_domain.TemplateAST) *ast_domain.TemplateAST {
	t.Helper()

	encoded, err := EncodeAST(original)
	require.NoError(t, err, "EncodeAST failed")
	require.NotEmpty(t, encoded, "EncodeAST returned empty bytes")

	decoded, err := DecodeAST(t.Context(), encoded)
	require.NoError(t, err, "DecodeAST failed")
	require.NotNil(t, decoded, "DecodeAST returned nil")

	return decoded
}

func TestRoundTrip_AttributeWritersKeepTheirRenderedValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		build func(writer *ast_domain.DirectWriter)
		name  string
	}{
		{name: "a string part", build: func(writer *ast_domain.DirectWriter) { writer.AppendString("card") }},
		{name: "an integer part", build: func(writer *ast_domain.DirectWriter) { writer.AppendInt(-42) }},
		{name: "an unsigned part", build: func(writer *ast_domain.DirectWriter) { writer.AppendUint(42) }},
		{name: "a float part", build: func(writer *ast_domain.DirectWriter) { writer.AppendFloat(1.5) }},
		{name: "a boolean part", build: func(writer *ast_domain.DirectWriter) { writer.AppendBool(true) }},
		{name: "an escaped string part", build: func(writer *ast_domain.DirectWriter) { writer.AppendEscapeString("<b>") }},
		{
			name: "several parts in sequence",
			build: func(writer *ast_domain.DirectWriter) {
				writer.AppendString("item-")
				writer.AppendInt(3)
				writer.AppendString(" active")
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			writer := &ast_domain.DirectWriter{}
			writer.SetName("class")
			testCase.build(writer)
			element := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}
			element.AttributeWriters = []*ast_domain.DirectWriter{writer}
			original := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{element}}

			decoded := mustRoundTrip(t, original)

			require.Len(t, decoded.RootNodes, 1)
			require.Len(t, decoded.RootNodes[0].AttributeWriters, 1)
			decodedWriter := decoded.RootNodes[0].AttributeWriters[0]
			assert.Equal(t, writer.Name, decodedWriter.Name)
			assert.Equal(t, writer.String(), decodedWriter.String())
		})
	}
}

func TestRoundTrip_DiagnosticDataSurvives(t *testing.T) {
	t.Parallel()

	diagnostic := ast_domain.NewDiagnostic(ast_domain.Warning, "unknown prop", "title", ast_domain.Location{}, "pages/home.pk")
	diagnostic.Data = map[string]any{"suggestion": "heading", "distance": float64(2), "candidates": []any{"heading", "label"}}
	original := &ast_domain.TemplateAST{Diagnostics: []*ast_domain.Diagnostic{diagnostic}}

	decoded := mustRoundTrip(t, original)

	require.Len(t, decoded.Diagnostics, 1)
	assert.Equal(t, diagnostic.Data, decoded.Diagnostics[0].Data)
}

func TestRoundTrip_DiagnosticDataKeepsEveryKind(t *testing.T) {
	t.Parallel()

	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("", 3600))
	diagnostic := ast_domain.NewDiagnostic(ast_domain.Warning, "kinds", "", ast_domain.Location{}, "pages/home.pk")
	diagnostic.Data = map[string]any{
		"null": nil, "bool": true, "int": int64(-1), "uint": uint64(1 << 63), "float": 1.5,
		"string": "s", "bytes": []byte{1}, "time": when, "list": []any{"a"}, "map": map[string]any{"k": "v"},
	}
	original := &ast_domain.TemplateAST{Diagnostics: []*ast_domain.Diagnostic{diagnostic}}

	decoded := mustRoundTrip(t, original)

	require.Len(t, decoded.Diagnostics, 1)
	assert.Equal(t, diagnostic.Data, decoded.Diagnostics[0].Data)
}

func TestDecodeAST_RejectsDiagnosticDataThatIsNotAMap(t *testing.T) {
	t.Parallel()

	frame, err := template_ast_pwk.EncodeTemplateAST(nil, &template_ast_pwk.TemplateAST{
		Diagnostics: []template_ast_pwk.Diagnostic{{Message: "bad", Data: new(wire.StringValue("text"))}},
	}, wire.WithChecksum(true))
	require.NoError(t, err)

	decoded, err := DecodeAST(t.Context(), frame)
	require.ErrorIs(t, err, errCorruptAST)
	require.ErrorIs(t, err, pwkvalue.ErrNotMap)
	assert.Nil(t, decoded)
}

func TestDecodeAST_RejectsUnstorableWriterPartType(t *testing.T) {
	t.Parallel()

	for _, partType := range []template_ast_pwk.WriterPartType{template_ast_pwk.WriterPartTypeANY, template_ast_pwk.WriterPartTypeFNV_ANY} {
		frame, err := template_ast_pwk.EncodeTemplateAST(nil, &template_ast_pwk.TemplateAST{
			RootNodes: []template_ast_pwk.TemplateNode{{
				TagName:          "div",
				AttributeWriters: []template_ast_pwk.DirectWriter{{Name: "class", Parts: []template_ast_pwk.WriterPart{{Type: partType}}}},
			}},
		}, wire.WithChecksum(true))
		require.NoError(t, err)

		decoded, err := DecodeAST(t.Context(), frame)
		require.ErrorIs(t, err, errCorruptAST)
		assert.Nil(t, decoded)
	}
}

func TestRoundTrip_KeyElidedIfElseChainPreservesChainID(t *testing.T) {
	t.Parallel()

	ifNode := (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}).
		SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, ChainID: 7})
	elseIfNode := (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}).
		SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{Type: ast_domain.DirectiveElseIf, ChainID: 7})
	elseNode := (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}).
		SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{Type: ast_domain.DirectiveElse, ChainID: 7})

	original := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{ifNode, elseIfNode, elseNode},
	}

	encoded, err := EncodeAST(original)
	require.NoError(t, err)

	decoded, err := DecodeAST(t.Context(), encoded)
	require.NoError(t, err)
	require.Len(t, decoded.RootNodes, 3)

	ifChainID := decoded.RootNodes[0].GetDirective(ast_domain.DirectiveIf).ChainID
	elseIfChainID := decoded.RootNodes[1].GetDirective(ast_domain.DirectiveElseIf).ChainID
	elseChainID := decoded.RootNodes[2].GetDirective(ast_domain.DirectiveElse).ChainID

	assert.NotZero(t, ifChainID)
	assert.Equal(t, ifChainID, elseIfChainID)
	assert.Equal(t, ifChainID, elseChainID)
}

func TestRoundTrip_DirectWriterBytesPartsUseByteString(t *testing.T) {
	t.Parallel()

	writer := ast_domain.GetDirectWriter()
	defer ast_domain.PutDirectWriter(writer)
	writer.SetName("data-bin")
	writer.AppendBytes([]byte{0x01, 'a', 'b', 0xff})
	writer.AppendEscapeBytes([]byte("<tag & 'q'>"))

	original := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:          ast_domain.NodeElement,
				TagName:           "div",
				TextContentWriter: writer,
			},
		},
	}

	encoded, err := EncodeAST(original)
	require.NoError(t, err)

	decoded, err := DecodeAST(t.Context(), encoded)
	require.NoError(t, err)
	require.Len(t, decoded.RootNodes, 1)
	require.NotNil(t, decoded.RootNodes[0].TextContentWriter)
	defer ast_domain.PutDirectWriter(decoded.RootNodes[0].TextContentWriter)

	require.Equal(t, 2, decoded.RootNodes[0].TextContentWriter.Len())
	assert.Equal(t, []byte{0x01, 'a', 'b', 0xff}, decoded.RootNodes[0].TextContentWriter.Part(0).BytesValue)
	assert.Equal(t, []byte("<tag & 'q'>"), decoded.RootNodes[0].TextContentWriter.Part(1).BytesValue)
}

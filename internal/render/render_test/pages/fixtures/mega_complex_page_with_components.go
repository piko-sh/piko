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

package fixtures

import (
	"piko.sh/piko/internal/ast/ast_domain"
)

// MegaComplexPageAST returns a complex template AST for testing purposes.
//
// Returns *ast_domain.TemplateAST which contains a multi-level page structure with
// header, navigation, main content, forms, and footer elements.
func MegaComplexPageAST() *ast_domain.TemplateAST {
	t := ast_domain.TemplateAST{}
	t.RootNodes = []*ast_domain.TemplateNode{
		ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
			{
				Name:           "id",
				Value:          "mega-complex-root",
				Location:       ast_domain.Location{},
				NameLocation:   ast_domain.Location{},
				AttributeRange: ast_domain.Range{},
			},
			{
				Name:           "data-testid",
				Value:          "root-element",
				Location:       ast_domain.Location{},
				NameLocation:   ast_domain.Location{},
				AttributeRange: ast_domain.Range{},
			},
		}, []*ast_domain.TemplateNode{
			ast_domain.NewElementNode("header", nil, []*ast_domain.TemplateNode{
				ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
					{
						Name:           "class",
						Value:          "logo-container",
						Location:       ast_domain.Location{},
						NameLocation:   ast_domain.Location{},
						AttributeRange: ast_domain.Range{},
					},
				}, []*ast_domain.TemplateNode{
					ast_domain.NewElementNode("piko:svg", []ast_domain.HTMLAttribute{
						{
							Name:           "src",
							Value:          "logo.svg",
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
						},
						{
							Name:           "class",
							Value:          "logo-class-from-component",
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
						},
						{
							Name:           "aria-label",
							Value:          "Company Logo",
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
						},
					}, nil),
				}),
				ast_domain.NewElementNode("nav", nil, []*ast_domain.TemplateNode{
					ast_domain.NewElementNode("piko:a", []ast_domain.HTMLAttribute{
						{
							Name:           "href",
							Value:          "/about-us",
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
						},
						{
							Name:           "class",
							Value:          "nav-link",
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
						},
					}, []*ast_domain.TemplateNode{
						ast_domain.NewTextNode("About"),
					}),
				}),
			}),
			ast_domain.NewElementNode("main", nil, []*ast_domain.TemplateNode{
				ast_domain.NewElementNode("h1", nil, []*ast_domain.TemplateNode{
					ast_domain.NewTextNode("Product Page for <Widget & Co.>"),
				}),
				ast_domain.NewElementNode("my-card", []ast_domain.HTMLAttribute{
					{
						Name:           "card-title",
						Value:          "The Amazing Widget",
						Location:       ast_domain.Location{},
						NameLocation:   ast_domain.Location{},
						AttributeRange: ast_domain.Range{},
					},
				}, []*ast_domain.TemplateNode{
					ast_domain.NewTextNode("This card will be eagerly loaded."),
				}),
				ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
					{
						Name:           "style",
						Value:          "border: 1px solid green; display: none !important;",
						Location:       ast_domain.Location{},
						NameLocation:   ast_domain.Location{},
						AttributeRange: ast_domain.Range{},
					},
				}, []*ast_domain.TemplateNode{
					ast_domain.NewTextNode("This content is hidden by p-show."),
				}),
				{
					NodeType:           ast_domain.NodeElement,
					TagName:            "div",
					InnerHTML:          "<strong>This is raw, unescaped HTML.</strong>",
					Children:           []*ast_domain.TemplateNode{},
					Key:                nil,
					GoAnnotations:      nil,
					RuntimeAnnotations: nil,
					TextContentWriter:  nil,
					TextContent:        "",
					PrerenderedHTML:    nil,
					Attributes:         nil,
					AttributeWriters:   nil,
					ClosingTagRange:    ast_domain.Range{},
					OpeningTagRange:    ast_domain.Range{},
					NodeRange:          ast_domain.Range{},
					Location:           ast_domain.Location{},
					PreferredFormat:    0,
					IsPooled:           false,
					IsContentEditable:  false,
					PreserveWhitespace: false,
					IsHoisted:          false,
				},
				{
					NodeType: ast_domain.NodeElement,
					TagName:  "form",
					RuntimeAnnotations: &ast_domain.RuntimeAnnotation{
						NeedsCSRF: true,
					},
					Attributes: []ast_domain.HTMLAttribute{
						{
							Name:           "method",
							Value:          "POST",
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
						},
					},
					Children: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{
							{
								Name:           "type",
								Value:          "text",
								Location:       ast_domain.Location{},
								NameLocation:   ast_domain.Location{},
								AttributeRange: ast_domain.Range{},
							},
							{
								Name:           "name",
								Value:          "email",
								Location:       ast_domain.Location{},
								NameLocation:   ast_domain.Location{},
								AttributeRange: ast_domain.Range{},
							},
						}, nil),
						(&ast_domain.TemplateNode{
							NodeType: ast_domain.NodeElement,
							TagName:  "button",
							Children: []*ast_domain.TemplateNode{
								ast_domain.NewTextNode("Submit"),
							},
							Key:                nil,
							GoAnnotations:      nil,
							RuntimeAnnotations: nil,
							TextContentWriter:  nil,
							TextContent:        "",
							InnerHTML:          "",
							PrerenderedHTML:    nil,
							Attributes:         nil,
							AttributeWriters:   nil,
							ClosingTagRange:    ast_domain.Range{},
							OpeningTagRange:    ast_domain.Range{},
							NodeRange:          ast_domain.Range{},
							Location:           ast_domain.Location{},
							PreferredFormat:    0,
							IsPooled:           false,
							IsContentEditable:  false,
							PreserveWhitespace: false,
							IsHoisted:          false,
						}).SetOnEvents(map[string][]ast_domain.Directive{
							"click": {
								{
									Type:           ast_domain.DirectiveOn,
									Modifier:       "action",
									RawExpression:  "submitFormAction",
									Expression:     nil,
									ChainKey:       nil,
									GoAnnotations:  nil,
									Arg:            "",
									EventModifiers: nil,
									Location:       ast_domain.Location{},
									NameLocation:   ast_domain.Location{},
									AttributeRange: ast_domain.Range{},
									ChainID:        0,
									IsStaticEvent:  false,
								},
							},
						}),
					},
					Key:                nil,
					GoAnnotations:      nil,
					TextContentWriter:  nil,
					TextContent:        "",
					InnerHTML:          "",
					PrerenderedHTML:    nil,
					AttributeWriters:   nil,
					ClosingTagRange:    ast_domain.Range{},
					OpeningTagRange:    ast_domain.Range{},
					NodeRange:          ast_domain.Range{},
					Location:           ast_domain.Location{},
					PreferredFormat:    0,
					IsPooled:           false,
					IsContentEditable:  false,
					PreserveWhitespace: false,
					IsHoisted:          false,
				},
				(&ast_domain.TemplateNode{
					NodeType: ast_domain.NodeElement,
					TagName:  "div",
					Children: []*ast_domain.TemplateNode{
						ast_domain.NewTextNode("Click me to show a toast."),
					},
					Key:                nil,
					GoAnnotations:      nil,
					RuntimeAnnotations: nil,
					TextContentWriter:  nil,
					TextContent:        "",
					InnerHTML:          "",
					PrerenderedHTML:    nil,
					Attributes:         nil,
					AttributeWriters:   nil,
					ClosingTagRange:    ast_domain.Range{},
					OpeningTagRange:    ast_domain.Range{},
					NodeRange:          ast_domain.Range{},
					Location:           ast_domain.Location{},
					PreferredFormat:    0,
					IsPooled:           false,
					IsContentEditable:  false,
					PreserveWhitespace: false,
					IsHoisted:          false,
				}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{
					Type:          ast_domain.DirectiveRef,
					RawExpression: "myDiv",
					Expression: &ast_domain.StringLiteral{
						Value:            "myDiv",
						GoAnnotations:    nil,
						RelativeLocation: ast_domain.Location{},
						SourceLength:     0,
					},
					ChainKey:       nil,
					GoAnnotations:  nil,
					Arg:            "",
					Modifier:       "",
					EventModifiers: nil,
					Location:       ast_domain.Location{},
					NameLocation:   ast_domain.Location{},
					AttributeRange: ast_domain.Range{},
					ChainID:        0,
					IsStaticEvent:  false,
				}).SetOnEvents(map[string][]ast_domain.Directive{
					"click": {
						{
							Type:           ast_domain.DirectiveOn,
							Modifier:       "helper",
							RawExpression:  "showToast('Clicked!')",
							Expression:     nil,
							ChainKey:       nil,
							GoAnnotations:  nil,
							Arg:            "",
							EventModifiers: nil,
							Location:       ast_domain.Location{},
							NameLocation:   ast_domain.Location{},
							AttributeRange: ast_domain.Range{},
							ChainID:        0,
							IsStaticEvent:  false,
						},
					},
				}),
				ast_domain.NewElementNode("another-component", nil, []*ast_domain.TemplateNode{
					ast_domain.NewTextNode("This one is lazy loaded."),
				}),
			}),
			ast_domain.NewElementNode("footer", nil, []*ast_domain.TemplateNode{
				{
					NodeType:           ast_domain.NodeComment,
					TextContent:        " End of complex page ",
					Key:                nil,
					GoAnnotations:      nil,
					RuntimeAnnotations: nil,
					TextContentWriter:  nil,
					TagName:            "",
					InnerHTML:          "",
					PrerenderedHTML:    nil,
					Children:           nil,
					Attributes:         nil,
					AttributeWriters:   nil,
					ClosingTagRange:    ast_domain.Range{},
					OpeningTagRange:    ast_domain.Range{},
					NodeRange:          ast_domain.Range{},
					Location:           ast_domain.Location{},
					PreferredFormat:    0,
					IsPooled:           false,
					IsContentEditable:  false,
					PreserveWhitespace: false,
					IsHoisted:          false,
				},
			}),
		}),
	}
	return &t
}

package test

import (
	goast "go/ast"
	"go/parser"

	"piko.sh/piko/internal/ast/ast_domain"
)

var GeneratedAST = func() *ast_domain.TemplateAST {
	typeExprFromString := func(s string) goast.Expr {
		expr, err := parser.ParseExpr(s)
		if err != nil {
			return nil
		}
		return expr
	}
	_ = typeExprFromString
	return &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			&ast_domain.TemplateNode{
				NodeType: ast_domain.NodeElement,
				Location: ast_domain.Location{
					Line:   39,
					Column: 2,
				},
				TagName: "main",
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					OriginalPackageAlias: new("main_aaf9a2e0"),
					OriginalSourcePath:   new("main.pk"),
					IsStructurallyStatic: true,
				},
				Key: &ast_domain.StringLiteral{
					Value: "r.0",
					RelativeLocation: ast_domain.Location{
						Line:   39,
						Column: 2,
					},
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						ResolvedType: &ast_domain.ResolvedTypeInfo{
							TypeExpression:       typeExprFromString("string"),
							PackageAlias:         "",
							CanonicalPackagePath: "",
						},
						OriginalSourcePath: new("main.pk"),
						Stringability:      1,
					},
				},
				Children: []*ast_domain.TemplateNode{
					&ast_domain.TemplateNode{
						NodeType: ast_domain.NodeElement,
						Location: ast_domain.Location{
							Line:   40,
							Column: 2,
						},
						TagName: "section",
						GoAnnotations: &ast_domain.GoGeneratorAnnotation{
							OriginalPackageAlias: new("partials_live_panel_05a4371a"),
							OriginalSourcePath:   new("partials/live_panel.pk"),
							PartialInfo: &ast_domain.PartialInvocationInfo{
								InvocationKey:       "live_panel_db6e2c17",
								PartialAlias:        "live_panel",
								PartialPackageName:  "partials_live_panel_05a4371a",
								InvokerPackageAlias: "main_aaf9a2e0",
								Location: ast_domain.Location{
									Line:   40,
									Column: 3,
								},
							},
						},
						Key: &ast_domain.StringLiteral{
							Value: "r.0:0",
							RelativeLocation: ast_domain.Location{
								Line:   40,
								Column: 2,
							},
							GoAnnotations: &ast_domain.GoGeneratorAnnotation{
								ResolvedType: &ast_domain.ResolvedTypeInfo{
									TypeExpression:       typeExprFromString("string"),
									PackageAlias:         "",
									CanonicalPackagePath: "",
								},
								OriginalSourcePath: new("partials/live_panel.pk"),
								Stringability:      1,
							},
						},
						Attributes: []ast_domain.HTMLAttribute{
							ast_domain.HTMLAttribute{
								Name:  "class",
								Value: "live-panel",
								Location: ast_domain.Location{
									Line:   40,
									Column: 18,
								},
								NameLocation: ast_domain.Location{
									Line:   40,
									Column: 11,
								},
							},
						},
						Children: []*ast_domain.TemplateNode{
							&ast_domain.TemplateNode{
								NodeType: ast_domain.NodeElement,
								Location: ast_domain.Location{
									Line:   36,
									Column: 2,
								},
								TagName: "header",
								GoAnnotations: &ast_domain.GoGeneratorAnnotation{
									OriginalPackageAlias: new("partials_shared_hero_c2c106cd"),
									OriginalSourcePath:   new("partials/shared_hero.pk"),
									PartialInfo: &ast_domain.PartialInvocationInfo{
										InvocationKey:       "shared_hero_live_panel_db6e2c17_9d89a20f",
										PartialAlias:        "shared_hero",
										PartialPackageName:  "partials_shared_hero_c2c106cd",
										InvokerPackageAlias: "partials_live_panel_05a4371a",
										Location: ast_domain.Location{
											Line:   41,
											Column: 3,
										},
									},
								},
								Key: &ast_domain.StringLiteral{
									Value: "r.0:0:0",
									RelativeLocation: ast_domain.Location{
										Line:   36,
										Column: 2,
									},
									GoAnnotations: &ast_domain.GoGeneratorAnnotation{
										ResolvedType: &ast_domain.ResolvedTypeInfo{
											TypeExpression:       typeExprFromString("string"),
											PackageAlias:         "",
											CanonicalPackagePath: "",
										},
										OriginalSourcePath: new("partials/shared_hero.pk"),
										Stringability:      1,
									},
								},
								Attributes: []ast_domain.HTMLAttribute{
									ast_domain.HTMLAttribute{
										Name:  "class",
										Value: "hero",
										Location: ast_domain.Location{
											Line:   36,
											Column: 17,
										},
										NameLocation: ast_domain.Location{
											Line:   36,
											Column: 10,
										},
									},
								},
								Children: []*ast_domain.TemplateNode{
									&ast_domain.TemplateNode{
										NodeType: ast_domain.NodeElement,
										Location: ast_domain.Location{
											Line:   42,
											Column: 4,
										},
										TagName: "h1",
										GoAnnotations: &ast_domain.GoGeneratorAnnotation{
											OriginalPackageAlias: new("partials_live_panel_05a4371a"),
											OriginalSourcePath:   new("partials/live_panel.pk"),
											IsStructurallyStatic: true,
										},
										Key: &ast_domain.StringLiteral{
											Value: "r.0:0:0:0",
											RelativeLocation: ast_domain.Location{
												Line:   42,
												Column: 4,
											},
											GoAnnotations: &ast_domain.GoGeneratorAnnotation{
												ResolvedType: &ast_domain.ResolvedTypeInfo{
													TypeExpression:       typeExprFromString("string"),
													PackageAlias:         "",
													CanonicalPackagePath: "",
												},
												OriginalSourcePath: new("partials/live_panel.pk"),
												Stringability:      1,
											},
										},
										Attributes: []ast_domain.HTMLAttribute{
											ast_domain.HTMLAttribute{
												Name:  "id",
												Value: "slotted-title",
												Location: ast_domain.Location{
													Line:   42,
													Column: 12,
												},
												NameLocation: ast_domain.Location{
													Line:   42,
													Column: 8,
												},
											},
										},
										Children: []*ast_domain.TemplateNode{
											&ast_domain.TemplateNode{
												NodeType: ast_domain.NodeText,
												Location: ast_domain.Location{
													Line:   42,
													Column: 27,
												},
												GoAnnotations: &ast_domain.GoGeneratorAnnotation{
													OriginalPackageAlias: new("partials_live_panel_05a4371a"),
													OriginalSourcePath:   new("partials/live_panel.pk"),
												},
												Key: &ast_domain.StringLiteral{
													Value: "r.0:0:0:0:0",
													RelativeLocation: ast_domain.Location{
														Line:   42,
														Column: 27,
													},
													GoAnnotations: &ast_domain.GoGeneratorAnnotation{
														ResolvedType: &ast_domain.ResolvedTypeInfo{
															TypeExpression:       typeExprFromString("string"),
															PackageAlias:         "",
															CanonicalPackagePath: "",
														},
														OriginalSourcePath: new("partials/live_panel.pk"),
														Stringability:      1,
													},
												},
												RichText: []ast_domain.TextPart{
													ast_domain.TextPart{
														IsLiteral: false,
														Location: ast_domain.Location{
															Line:   42,
															Column: 30,
														},
														RawExpression: "state.Title",
														Expression: &ast_domain.MemberExpression{
															Base: &ast_domain.Identifier{
																Name: "state",
																RelativeLocation: ast_domain.Location{
																	Line:   1,
																	Column: 1,
																},
																GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																	ResolvedType: &ast_domain.ResolvedTypeInfo{
																		TypeExpression:       typeExprFromString("partials_live_panel_05a4371a.Response"),
																		PackageAlias:         "partials_live_panel_05a4371a",
																		CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
																		UnderlyingTypeString: "struct{Title string; LiveCount int}",
																	},
																	Symbol: &ast_domain.ResolvedSymbol{
																		Name: "state",
																		ReferenceLocation: ast_domain.Location{
																			Line:   42,
																			Column: 30,
																		},
																		DeclarationLocation: ast_domain.Location{
																			Line:   0,
																			Column: 0,
																		},
																	},
																	BaseCodeGenVarName: new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
																	OriginalSourcePath: new("partials/live_panel.pk"),
																},
															},
															Property: &ast_domain.Identifier{
																Name: "Title",
																RelativeLocation: ast_domain.Location{
																	Line:   1,
																	Column: 7,
																},
																GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																	ResolvedType: &ast_domain.ResolvedTypeInfo{
																		TypeExpression:       typeExprFromString("string"),
																		PackageAlias:         "partials_live_panel_05a4371a",
																		CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
																	},
																	Symbol: &ast_domain.ResolvedSymbol{
																		Name: "Title",
																		ReferenceLocation: ast_domain.Location{
																			Line:   42,
																			Column: 30,
																		},
																		DeclarationLocation: ast_domain.Location{
																			Line:   30,
																			Column: 2,
																		},
																	},
																	BaseCodeGenVarName:  new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
																	OriginalSourcePath:  new("partials/live_panel.pk"),
																	GeneratedSourcePath: new("dist/partials/partials_live_panel_05a4371a/generated.go"),
																	Stringability:       1,
																},
															},
															Optional: false,
															Computed: false,
															RelativeLocation: ast_domain.Location{
																Line:   1,
																Column: 1,
															},
															GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																ResolvedType: &ast_domain.ResolvedTypeInfo{
																	TypeExpression:       typeExprFromString("string"),
																	PackageAlias:         "partials_live_panel_05a4371a",
																	CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
																},
																Symbol: &ast_domain.ResolvedSymbol{
																	Name: "Title",
																	ReferenceLocation: ast_domain.Location{
																		Line:   42,
																		Column: 30,
																	},
																	DeclarationLocation: ast_domain.Location{
																		Line:   30,
																		Column: 2,
																	},
																},
																BaseCodeGenVarName:  new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
																OriginalSourcePath:  new("partials/live_panel.pk"),
																GeneratedSourcePath: new("dist/partials/partials_live_panel_05a4371a/generated.go"),
																Stringability:       1,
															},
														},
														GoAnnotations: &ast_domain.GoGeneratorAnnotation{
															ResolvedType: &ast_domain.ResolvedTypeInfo{
																TypeExpression:       typeExprFromString("string"),
																PackageAlias:         "partials_live_panel_05a4371a",
																CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
															},
															Symbol: &ast_domain.ResolvedSymbol{
																Name: "Title",
																ReferenceLocation: ast_domain.Location{
																	Line:   42,
																	Column: 30,
																},
																DeclarationLocation: ast_domain.Location{
																	Line:   30,
																	Column: 2,
																},
															},
															BaseCodeGenVarName:  new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
															OriginalSourcePath:  new("partials/live_panel.pk"),
															GeneratedSourcePath: new("dist/partials/partials_live_panel_05a4371a/generated.go"),
															Stringability:       1,
														},
													},
												},
											},
										},
									},
									&ast_domain.TemplateNode{
										NodeType: ast_domain.NodeElement,
										Location: ast_domain.Location{
											Line:   43,
											Column: 4,
										},
										TagName: "span",
										GoAnnotations: &ast_domain.GoGeneratorAnnotation{
											OriginalPackageAlias: new("partials_live_panel_05a4371a"),
											OriginalSourcePath:   new("partials/live_panel.pk"),
											IsStructurallyStatic: true,
										},
										Key: &ast_domain.StringLiteral{
											Value: "r.0:0:0:1",
											RelativeLocation: ast_domain.Location{
												Line:   43,
												Column: 4,
											},
											GoAnnotations: &ast_domain.GoGeneratorAnnotation{
												ResolvedType: &ast_domain.ResolvedTypeInfo{
													TypeExpression:       typeExprFromString("string"),
													PackageAlias:         "",
													CanonicalPackagePath: "",
												},
												OriginalSourcePath: new("partials/live_panel.pk"),
												Stringability:      1,
											},
										},
										Attributes: []ast_domain.HTMLAttribute{
											ast_domain.HTMLAttribute{
												Name:  "id",
												Value: "slotted-count",
												Location: ast_domain.Location{
													Line:   43,
													Column: 14,
												},
												NameLocation: ast_domain.Location{
													Line:   43,
													Column: 10,
												},
											},
										},
										Children: []*ast_domain.TemplateNode{
											&ast_domain.TemplateNode{
												NodeType: ast_domain.NodeText,
												Location: ast_domain.Location{
													Line:   43,
													Column: 29,
												},
												GoAnnotations: &ast_domain.GoGeneratorAnnotation{
													OriginalPackageAlias: new("partials_live_panel_05a4371a"),
													OriginalSourcePath:   new("partials/live_panel.pk"),
												},
												Key: &ast_domain.StringLiteral{
													Value: "r.0:0:0:1:0",
													RelativeLocation: ast_domain.Location{
														Line:   43,
														Column: 29,
													},
													GoAnnotations: &ast_domain.GoGeneratorAnnotation{
														ResolvedType: &ast_domain.ResolvedTypeInfo{
															TypeExpression:       typeExprFromString("string"),
															PackageAlias:         "",
															CanonicalPackagePath: "",
														},
														OriginalSourcePath: new("partials/live_panel.pk"),
														Stringability:      1,
													},
												},
												RichText: []ast_domain.TextPart{
													ast_domain.TextPart{
														IsLiteral: false,
														Location: ast_domain.Location{
															Line:   43,
															Column: 32,
														},
														RawExpression: "state.LiveCount",
														Expression: &ast_domain.MemberExpression{
															Base: &ast_domain.Identifier{
																Name: "state",
																RelativeLocation: ast_domain.Location{
																	Line:   1,
																	Column: 1,
																},
																GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																	ResolvedType: &ast_domain.ResolvedTypeInfo{
																		TypeExpression:       typeExprFromString("partials_live_panel_05a4371a.Response"),
																		PackageAlias:         "partials_live_panel_05a4371a",
																		CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
																		UnderlyingTypeString: "struct{Title string; LiveCount int}",
																	},
																	Symbol: &ast_domain.ResolvedSymbol{
																		Name: "state",
																		ReferenceLocation: ast_domain.Location{
																			Line:   43,
																			Column: 32,
																		},
																		DeclarationLocation: ast_domain.Location{
																			Line:   0,
																			Column: 0,
																		},
																	},
																	BaseCodeGenVarName: new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
																	OriginalSourcePath: new("partials/live_panel.pk"),
																},
															},
															Property: &ast_domain.Identifier{
																Name: "LiveCount",
																RelativeLocation: ast_domain.Location{
																	Line:   1,
																	Column: 7,
																},
																GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																	ResolvedType: &ast_domain.ResolvedTypeInfo{
																		TypeExpression:       typeExprFromString("int"),
																		PackageAlias:         "partials_live_panel_05a4371a",
																		CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
																	},
																	Symbol: &ast_domain.ResolvedSymbol{
																		Name: "LiveCount",
																		ReferenceLocation: ast_domain.Location{
																			Line:   43,
																			Column: 32,
																		},
																		DeclarationLocation: ast_domain.Location{
																			Line:   31,
																			Column: 2,
																		},
																	},
																	BaseCodeGenVarName:  new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
																	OriginalSourcePath:  new("partials/live_panel.pk"),
																	GeneratedSourcePath: new("dist/partials/partials_live_panel_05a4371a/generated.go"),
																	Stringability:       1,
																},
															},
															Optional: false,
															Computed: false,
															RelativeLocation: ast_domain.Location{
																Line:   1,
																Column: 1,
															},
															GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																ResolvedType: &ast_domain.ResolvedTypeInfo{
																	TypeExpression:       typeExprFromString("int"),
																	PackageAlias:         "partials_live_panel_05a4371a",
																	CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
																},
																Symbol: &ast_domain.ResolvedSymbol{
																	Name: "LiveCount",
																	ReferenceLocation: ast_domain.Location{
																		Line:   43,
																		Column: 32,
																	},
																	DeclarationLocation: ast_domain.Location{
																		Line:   31,
																		Column: 2,
																	},
																},
																BaseCodeGenVarName:  new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
																OriginalSourcePath:  new("partials/live_panel.pk"),
																GeneratedSourcePath: new("dist/partials/partials_live_panel_05a4371a/generated.go"),
																Stringability:       1,
															},
														},
														GoAnnotations: &ast_domain.GoGeneratorAnnotation{
															ResolvedType: &ast_domain.ResolvedTypeInfo{
																TypeExpression:       typeExprFromString("int"),
																PackageAlias:         "partials_live_panel_05a4371a",
																CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_live_panel_05a4371a",
															},
															Symbol: &ast_domain.ResolvedSymbol{
																Name: "LiveCount",
																ReferenceLocation: ast_domain.Location{
																	Line:   43,
																	Column: 32,
																},
																DeclarationLocation: ast_domain.Location{
																	Line:   31,
																	Column: 2,
																},
															},
															BaseCodeGenVarName:  new("partials_live_panel_05a4371aData_live_panel_db6e2c17"),
															OriginalSourcePath:  new("partials/live_panel.pk"),
															GeneratedSourcePath: new("dist/partials/partials_live_panel_05a4371a/generated.go"),
															Stringability:       1,
														},
													},
												},
											},
										},
									},
									&ast_domain.TemplateNode{
										NodeType: ast_domain.NodeElement,
										Location: ast_domain.Location{
											Line:   38,
											Column: 3,
										},
										TagName: "p",
										GoAnnotations: &ast_domain.GoGeneratorAnnotation{
											OriginalPackageAlias: new("partials_shared_hero_c2c106cd"),
											OriginalSourcePath:   new("partials/shared_hero.pk"),
											IsStructurallyStatic: true,
										},
										Key: &ast_domain.StringLiteral{
											Value: "r.0:0:0:2",
											RelativeLocation: ast_domain.Location{
												Line:   38,
												Column: 3,
											},
											GoAnnotations: &ast_domain.GoGeneratorAnnotation{
												ResolvedType: &ast_domain.ResolvedTypeInfo{
													TypeExpression:       typeExprFromString("string"),
													PackageAlias:         "",
													CanonicalPackagePath: "",
												},
												OriginalSourcePath: new("partials/shared_hero.pk"),
												Stringability:      1,
											},
										},
										Attributes: []ast_domain.HTMLAttribute{
											ast_domain.HTMLAttribute{
												Name:  "class",
												Value: "tagline",
												Location: ast_domain.Location{
													Line:   38,
													Column: 13,
												},
												NameLocation: ast_domain.Location{
													Line:   38,
													Column: 6,
												},
											},
										},
										Children: []*ast_domain.TemplateNode{
											&ast_domain.TemplateNode{
												NodeType: ast_domain.NodeText,
												Location: ast_domain.Location{
													Line:   38,
													Column: 22,
												},
												GoAnnotations: &ast_domain.GoGeneratorAnnotation{
													OriginalPackageAlias: new("partials_shared_hero_c2c106cd"),
													OriginalSourcePath:   new("partials/shared_hero.pk"),
												},
												Key: &ast_domain.StringLiteral{
													Value: "r.0:0:0:2:0",
													RelativeLocation: ast_domain.Location{
														Line:   38,
														Column: 22,
													},
													GoAnnotations: &ast_domain.GoGeneratorAnnotation{
														ResolvedType: &ast_domain.ResolvedTypeInfo{
															TypeExpression:       typeExprFromString("string"),
															PackageAlias:         "",
															CanonicalPackagePath: "",
														},
														OriginalSourcePath: new("partials/shared_hero.pk"),
														Stringability:      1,
													},
												},
												RichText: []ast_domain.TextPart{
													ast_domain.TextPart{
														IsLiteral: false,
														Location: ast_domain.Location{
															Line:   38,
															Column: 25,
														},
														RawExpression: "state.Tagline",
														Expression: &ast_domain.MemberExpression{
															Base: &ast_domain.Identifier{
																Name: "state",
																RelativeLocation: ast_domain.Location{
																	Line:   1,
																	Column: 1,
																},
																GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																	ResolvedType: &ast_domain.ResolvedTypeInfo{
																		TypeExpression:       typeExprFromString("partials_shared_hero_c2c106cd.Response"),
																		PackageAlias:         "partials_shared_hero_c2c106cd",
																		CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_shared_hero_c2c106cd",
																		UnderlyingTypeString: "struct{Tagline string}",
																	},
																	Symbol: &ast_domain.ResolvedSymbol{
																		Name: "state",
																		ReferenceLocation: ast_domain.Location{
																			Line:   38,
																			Column: 25,
																		},
																		DeclarationLocation: ast_domain.Location{
																			Line:   0,
																			Column: 0,
																		},
																	},
																	BaseCodeGenVarName: new("partials_shared_hero_c2c106cdData_shared_hero_live_panel_db6e2c17_9d89a20f"),
																	OriginalSourcePath: new("partials/shared_hero.pk"),
																},
															},
															Property: &ast_domain.Identifier{
																Name: "Tagline",
																RelativeLocation: ast_domain.Location{
																	Line:   1,
																	Column: 7,
																},
																GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																	ResolvedType: &ast_domain.ResolvedTypeInfo{
																		TypeExpression:       typeExprFromString("string"),
																		PackageAlias:         "partials_shared_hero_c2c106cd",
																		CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_shared_hero_c2c106cd",
																	},
																	Symbol: &ast_domain.ResolvedSymbol{
																		Name: "Tagline",
																		ReferenceLocation: ast_domain.Location{
																			Line:   38,
																			Column: 25,
																		},
																		DeclarationLocation: ast_domain.Location{
																			Line:   27,
																			Column: 2,
																		},
																	},
																	BaseCodeGenVarName:  new("partials_shared_hero_c2c106cdData_shared_hero_live_panel_db6e2c17_9d89a20f"),
																	OriginalSourcePath:  new("partials/shared_hero.pk"),
																	GeneratedSourcePath: new("dist/partials/partials_shared_hero_c2c106cd/generated.go"),
																	Stringability:       1,
																},
															},
															Optional: false,
															Computed: false,
															RelativeLocation: ast_domain.Location{
																Line:   1,
																Column: 1,
															},
															GoAnnotations: &ast_domain.GoGeneratorAnnotation{
																ResolvedType: &ast_domain.ResolvedTypeInfo{
																	TypeExpression:       typeExprFromString("string"),
																	PackageAlias:         "partials_shared_hero_c2c106cd",
																	CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_shared_hero_c2c106cd",
																},
																Symbol: &ast_domain.ResolvedSymbol{
																	Name: "Tagline",
																	ReferenceLocation: ast_domain.Location{
																		Line:   38,
																		Column: 25,
																	},
																	DeclarationLocation: ast_domain.Location{
																		Line:   27,
																		Column: 2,
																	},
																},
																BaseCodeGenVarName:  new("partials_shared_hero_c2c106cdData_shared_hero_live_panel_db6e2c17_9d89a20f"),
																OriginalSourcePath:  new("partials/shared_hero.pk"),
																GeneratedSourcePath: new("dist/partials/partials_shared_hero_c2c106cd/generated.go"),
																Stringability:       1,
															},
														},
														GoAnnotations: &ast_domain.GoGeneratorAnnotation{
															ResolvedType: &ast_domain.ResolvedTypeInfo{
																TypeExpression:       typeExprFromString("string"),
																PackageAlias:         "partials_shared_hero_c2c106cd",
																CanonicalPackagePath: "testcase_112_slotted_partial_state_in_nested_partial/dist/partials/partials_shared_hero_c2c106cd",
															},
															Symbol: &ast_domain.ResolvedSymbol{
																Name: "Tagline",
																ReferenceLocation: ast_domain.Location{
																	Line:   38,
																	Column: 25,
																},
																DeclarationLocation: ast_domain.Location{
																	Line:   27,
																	Column: 2,
																},
															},
															BaseCodeGenVarName:  new("partials_shared_hero_c2c106cdData_shared_hero_live_panel_db6e2c17_9d89a20f"),
															OriginalSourcePath:  new("partials/shared_hero.pk"),
															GeneratedSourcePath: new("dist/partials/partials_shared_hero_c2c106cd/generated.go"),
															Stringability:       1,
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}()

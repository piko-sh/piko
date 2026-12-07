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

package analysis_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestPartialsWithQueryProps(t *testing.T) {
	t.Parallel()

	assert.Nil(t, analysis.PartialsWithQueryProps(nil, nil))

	withPrimitiveQuery := &annotator_dto.VirtualComponent{
		HashedName:             "pub_prim",
		IsPublic:               true,
		HasPrimitiveQueryProps: true,
	}
	withNoQuery := &annotator_dto.VirtualComponent{
		HashedName:             "pub_none",
		IsPublic:               true,
		HasPrimitiveQueryProps: false,
	}
	privateWithQuery := &annotator_dto.VirtualComponent{
		HashedName:             "priv_prim",
		IsPublic:               false,
		HasPrimitiveQueryProps: true,
	}

	makePartialNode := func(pkgName, invKey string) *ast_domain.TemplateNode {
		node := ast_domain.NewElementNode("div", nil, nil)
		node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			PartialInfo: &ast_domain.PartialInvocationInfo{
				InvocationKey:      invKey,
				PartialPackageName: pkgName,
			},
		}
		return node
	}

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			makePartialNode("pub_prim", "k1"),
			makePartialNode("pub_prim", "k2"),
			makePartialNode("pub_none", "k3"),
			makePartialNode("priv_prim", "k4"),
		},
	}
	components := map[string]*annotator_dto.VirtualComponent{
		withPrimitiveQuery.HashedName: withPrimitiveQuery,
		withNoQuery.HashedName:        withNoQuery,
		privateWithQuery.HashedName:   privateWithQuery,
	}

	got := analysis.PartialsWithQueryProps(template, components)
	assert.Equal(t, map[string]bool{
		"pub_prim": true,
		"pub_none": false,
	}, got)
}

func TestAnnotationFromExpression_ReturnsMidendDTOAnnotations(t *testing.T) {
	t.Parallel()

	assert.Nil(t, analysis.AnnotationFromExpression(nil))

	mergeAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
	}
	staticMerge := midend_dto.NewStaticMerge("base", &ast_domain.Identifier{
		Name:          "extra",
		GoAnnotations: mergeAnn,
	})
	assert.Same(t, mergeAnn, analysis.AnnotationFromExpression(staticMerge))

	classAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "map[string]bool"},
	}
	classParts := &midend_dto.ClassParts{
		GoAnnotations: classAnn,
		Static:        "base",
	}
	assert.Same(t, classAnn, analysis.AnnotationFromExpression(classParts))

	styleAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "map[string]string"},
	}
	styleDecls := &midend_dto.StyleDeclarations{
		GoAnnotations: styleAnn,
	}
	assert.Same(t, styleAnn, analysis.AnnotationFromExpression(styleDecls))
}

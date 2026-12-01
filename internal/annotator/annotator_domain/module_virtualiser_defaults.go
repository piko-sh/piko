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
	goast "go/ast"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// withDefaultBoilerplate adds any missing script, facade import and default Render and
// CachePolicy functions.
//
// When defaults are needed, the result owns its script file and its import and
// declaration slices. The template and other fields remain shared.
//
// Takes parsedComp (*annotator_dto.ParsedComponent) which is the parsed component.
//
// Returns *annotator_dto.ParsedComponent which is parsedComp itself or its copy with the
// defaults injected.
func withDefaultBoilerplate(parsedComp *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
	if parsedComp.Script != nil && hasDefaultBoilerplate(parsedComp.Script.AST) {
		return parsedComp
	}
	copied := new(*parsedComp)
	if parsedComp.Script != nil {
		script := new(*parsedComp.Script)
		if script.AST != nil {
			file := new(*script.AST)
			file.Imports = slices.Clone(file.Imports)
			file.Decls = slices.Clone(file.Decls)
			script.AST = file
		}
		copied.Script = script
	}
	injectDefaultsInto(copied)
	return copied
}

// hasDefaultBoilerplate reports whether a script file already imports the piko facade and
// declares the Render and CachePolicy functions, so injection would change nothing.
//
// Takes scriptAST (*goast.File) which is the script file, or nil.
//
// Returns bool which is false when injection would write to the file.
func hasDefaultBoilerplate(scriptAST *goast.File) bool {
	if scriptAST == nil || !importsPath(scriptAST, pikoFacadePath) {
		return false
	}
	return hasFuncDecl(scriptAST, renderFuncName) && hasFuncDecl(scriptAST, cachePolicyFuncName)
}

// importsPath reports whether a script file imports a path.
//
// Takes scriptAST (*goast.File) which is the script file.
// Takes importPath (string) which is the unquoted import path.
//
// Returns bool which is true when an import spec names the path, compared as
// ensureImportAndGetAlias compares it.
func importsPath(scriptAST *goast.File, importPath string) bool {
	for _, spec := range scriptAST.Imports {
		if importSpecPath(spec) == importPath {
			return true
		}
	}
	return false
}

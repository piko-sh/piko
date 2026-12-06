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
	goparser "go/parser"
	"go/token"
	"strconv"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	// declarationKeyFunction prefixes the key of a function or method.
	declarationKeyFunction = "func:"

	// declarationKeyType prefixes the key of a type.
	declarationKeyType = "type:"

	// declarationKeyField prefixes the key of a struct field or interface method.
	declarationKeyField = "field:"

	// declarationKeyValue prefixes the key of a variable or constant.
	declarationKeyValue = "value:"

	// blankIdentifier is the blank identifier, which declares nothing to find.
	blankIdentifier = "_"
)

// keyedDeclaration is a declared name with the key that identifies it in its file.
type keyedDeclaration struct {
	// name is the declared name.
	name *goast.Ident

	// key is the declaration's kind, owner and name, and its occurrence among declarations
	// with the same kind, owner and name.
	key string
}

// declarationSourceMap pairs the names a printed virtual Go file declares with the same
// declarations in the component's script, so a position type introspection records in the
// virtual file maps to the script exactly.
//
// Declarations pair by kind, owner, name and occurrence, so the declarations the rewrite
// adds (import uses, default functions) and the order it gives the imports do not disturb
// the pairing. A declaration without a script position (an injected default) has no
// entry.
//
// Takes script (*annotator_dto.ParsedScript) which is the parsed script, with the
// positions of its file set.
// Takes printed ([]byte) which is the printed virtual Go file.
//
// Returns annotator_dto.DeclarationSourceMap which has at most one entry per name the
// virtual file declares, or nil when either side cannot be read.
func declarationSourceMap(script *annotator_dto.ParsedScript, printed []byte) annotator_dto.DeclarationSourceMap {
	if script == nil || script.AST == nil || script.Fset == nil {
		return nil
	}
	printedSet := token.NewFileSet()
	printedFile, err := goparser.ParseFile(printedSet, "", printed, goparser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	scriptNames := make(map[string]*goast.Ident)
	for _, declaration := range keyedDeclarations(script.AST) {
		scriptNames[declaration.key] = declaration.name
	}
	sourceMap := make(annotator_dto.DeclarationSourceMap, len(scriptNames))
	for _, declaration := range keyedDeclarations(printedFile) {
		scriptName, found := scriptNames[declaration.key]
		if !found || !scriptName.Pos().IsValid() || script.Fset.File(scriptName.Pos()) == nil {
			continue
		}
		virtual := printedSet.Position(declaration.name.Pos())
		source := script.Fset.Position(scriptName.Pos())
		sourceMap[annotator_dto.DeclarationPosition{Line: virtual.Line, Column: virtual.Column}] =
			annotator_dto.DeclarationPosition{Line: source.Line, Column: source.Column}
	}
	return sourceMap
}

// keyedDeclarations lists the names a file declares outside function bodies, each with
// its key.
//
// Takes file (*goast.File) which is the file.
//
// Returns []keyedDeclaration which holds the names in source order.
func keyedDeclarations(file *goast.File) []keyedDeclaration {
	occurrences := make(map[string]int)
	var declarations []keyedDeclaration
	add := func(key string, name *goast.Ident) {
		if name == nil || name.Name == blankIdentifier {
			return
		}
		occurrence := occurrences[key]
		occurrences[key] = occurrence + 1
		declarations = append(declarations, keyedDeclaration{name: name, key: key + "#" + strconv.Itoa(occurrence)})
	}
	for _, declaration := range file.Decls {
		switch typed := declaration.(type) {
		case *goast.FuncDecl:
			add(declarationKeyFunction+receiverName(typed)+"."+typed.Name.Name, typed.Name)
		case *goast.GenDecl:
			addGeneralDeclaration(typed, add)
		}
	}
	return declarations
}

// addGeneralDeclaration adds the types, fields and values a general declaration declares.
//
// Takes declaration (*goast.GenDecl) which is the declaration.
// Takes add (func(key string, name *goast.Ident)) which records one declared name.
func addGeneralDeclaration(declaration *goast.GenDecl, add func(key string, name *goast.Ident)) {
	for _, spec := range declaration.Specs {
		switch specification := spec.(type) {
		case *goast.TypeSpec:
			add(declarationKeyType+specification.Name.Name, specification.Name)
			owner := declarationKeyField + specification.Name.Name + "."
			for _, field := range appendFieldNames(nil, specification.Type) {
				add(owner+field.Name, field)
			}
		case *goast.ValueSpec:
			for _, name := range specification.Names {
				add(declarationKeyValue+name.Name, name)
			}
		}
	}
}

// receiverName returns the name of a method's receiver type, or empty for a function.
//
// Takes function (*goast.FuncDecl) which is the declaration.
//
// Returns string which is the receiver type's name.
func receiverName(function *goast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return ""
	}
	if name := embeddedFieldName(function.Recv.List[0].Type); name != nil {
		return name.Name
	}
	return ""
}

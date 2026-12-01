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
	"bytes"
	"encoding/hex"
	goast "go/ast"
	"go/printer"
	"go/token"
	"strings"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// scriptInterfaceDigest hashes the script inputs that can affect types outside function
// bodies.
//
// The digest includes declarations, imports, package aliases used inside bodies and the
// component's introspection inputs. It ignores positions, comments and other changes
// inside function bodies.
//
// Takes component (*annotator_dto.ParsedComponent) which is the parsed component.
//
// Returns string which is the digest, or empty when the component has no script.
func scriptInterfaceDigest(component *annotator_dto.ParsedComponent) string {
	if component == nil || component.Script == nil || component.Script.AST == nil {
		return ""
	}
	file := component.Script.AST
	hasher := xxhash.New()
	for _, declaration := range file.Decls {
		_, _ = hasher.Write(printBodilessDeclaration(declaration))
		_, _ = hasher.WriteString("\x1e")
	}
	_, _ = hasher.WriteString("uses\x1f" + strings.Join(bodyPackageUses(file), ","))
	_, _ = hasher.WriteString("\x1eprojection\x1f" + Phase1ProjectionOf(component).Digest())
	return hex.EncodeToString(hasher.Sum(nil))
}

// printBodilessDeclaration prints a declaration without function bodies, comments or
// position-dependent layout.
//
// Takes declaration (goast.Decl) which is the declaration. It is not modified.
//
// Returns []byte which is the printed declaration.
func printBodilessDeclaration(declaration goast.Decl) []byte {
	var printed goast.Node
	switch typed := declaration.(type) {
	case *goast.FuncDecl:
		bodiless := *typed
		bodiless.Doc = nil
		bodiless.Body = nil
		printed = &bodiless
	case *goast.GenDecl:
		withoutDoc := *typed
		withoutDoc.Doc = nil
		printed = &withoutDoc
	default:
		printed = declaration
	}
	var buffer bytes.Buffer
	if err := printer.Fprint(&buffer, token.NewFileSet(), printed); err != nil {
		return []byte("unprintable")
	}
	return buffer.Bytes()
}

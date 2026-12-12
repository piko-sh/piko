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
	goast "go/ast"

	"piko.sh/goastutil"
)

// strLit returns a Go AST string literal node for value.
//
// Takes value (string) which supplies the literal value.
//
// Returns *goast.BasicLit which represents the quoted string.
func strLit(value string) *goast.BasicLit {
	return goastutil.StrLit(value)
}

// intLit returns a Go AST integer literal node for value.
//
// Takes value (int) which supplies the literal value.
//
// Returns *goast.BasicLit which represents the integer.
func intLit(value int) *goast.BasicLit {
	return goastutil.IntLit(value)
}

// ident creates a Go AST identifier node.
//
// Takes name (string) which supplies the Go name.
//
// Returns *goast.Ident which names the Go identifier.
func ident(name string) *goast.Ident {
	return &goast.Ident{Name: name}
}

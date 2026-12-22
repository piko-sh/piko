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

package htmllexer

import (
	"errors"
)

var (
	// ErrUnterminatedForeignContent is reported by Err when an <svg> or <math> block
	// reaches the end of the source before its closing tag. The lexer still emits the
	// block as one SVGToken or MathToken that runs to the end of the source.
	ErrUnterminatedForeignContent = errors.New("unterminated foreign content")

	// errForeignContentTooDeep is joined to ErrUnterminatedForeignContent when an <svg> or
	// <math> block nests more of its own elements than maxForeignDepth allows.
	errForeignContentTooDeep = errors.New("foreign content nested too deeply")
)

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

// Package ast_domain parses Piko templates into syntax trees and evaluates template
// expressions.
//
// [ExpressionUsesName], [UsesNames] and [LoopBodyUsesNames] respect loop-variable
// shadowing. Member names and linked-message key paths do not count as variable reads.
//
// Parallel traversal requires a read-only tree. Clone a [TemplateAST] or [TemplateNode]
// before modifying it independently of the original. Each [RenderArena] belongs to one
// goroutine.
package ast_domain

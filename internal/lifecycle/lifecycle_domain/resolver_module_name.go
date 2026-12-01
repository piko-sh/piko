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

package lifecycle_domain

import (
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// ResolverModuleName returns the Go module name from resolver for @/ alias rewriting
// during TypeScript transpilation, or "" when no resolver is available.
//
// Takes resolver (resolver_domain.ResolverPort) which may be nil.
//
// Returns string which is the module name, or empty when unavailable.
func ResolverModuleName(resolver resolver_domain.ResolverPort) string {
	if resolver == nil {
		return ""
	}
	return resolver.GetModuleName()
}

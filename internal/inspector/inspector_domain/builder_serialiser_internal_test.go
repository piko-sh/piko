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

package inspector_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"golang.org/x/tools/go/packages"
)

func TestDiscoverAllPackagesWalksButSkipsTheRegistrationPackage(t *testing.T) {
	t.Parallel()

	page := &packages.Package{PkgPath: "example.com/app/dist/pages/home", Imports: map[string]*packages.Package{}}
	registration := &packages.Package{PkgPath: "example.com/app/dist", Imports: map[string]*packages.Package{page.PkgPath: page}}
	root := &packages.Package{PkgPath: "example.com/app", Imports: map[string]*packages.Package{registration.PkgPath: registration}}

	discovered := discoverAllPackages([]*packages.Package{root}, "example.com/app")

	assert.Contains(t, discovered, "example.com/app", "main keeps its encoding: the inspector's lookups read it")
	assert.Contains(t, discovered, page.PkgPath, "packages reached through the registration package are still discovered")
	assert.NotContains(t, discovered, registration.PkgPath)
	assert.False(t, isRegistrationPackage(registration.PkgPath, ""))
}

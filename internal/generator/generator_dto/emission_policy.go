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

package generator_dto

// EmissionPolicy configures how components are emitted as Go code.
type EmissionPolicy struct {
	// EnableStaticHoisting hoists static subtrees out of render functions.
	EnableStaticHoisting bool

	// EnablePrerendering prerenders static HTML at generation time (never for emails or
	// PDFs).
	EnablePrerendering bool

	// StripHTMLComments removes HTML comments from emitted output.
	StripHTMLComments bool

	// EnableDwarfLineDirectives emits //line directives mapping generated code to its .pk
	// source.
	EnableDwarfLineDirectives bool

	// FormatGeneratedCode runs go/format on emitted code.
	FormatGeneratedCode bool

	// VerifyGeneratedCode re-parses emitted code to confirm it is valid Go.
	VerifyGeneratedCode bool
}

// PlaygroundPolicy configures playground emission using the compiler's static hoisting
// setting.
//
// Takes staticHoisting (bool) which is the compiler's static hoisting setting.
//
// Returns EmissionPolicy which is the playground policy.
func PlaygroundPolicy(staticHoisting bool) EmissionPolicy {
	return EmissionPolicy{
		EnableStaticHoisting:      staticHoisting,
		EnablePrerendering:        false,
		StripHTMLComments:         false,
		EnableDwarfLineDirectives: false,
		FormatGeneratedCode:       false,
		VerifyGeneratedCode:       false,
	}
}

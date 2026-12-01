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

package generator_domain

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
)

// newComponentRequest builds a generation request from an annotated component and its
// emission policy.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the virtual component to
// emit.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
// Takes baseDir (string) which is the project root.
// Takes moduleName (string) which is the project module name.
//
// Returns generator_dto.GenerateRequest which configures emission for the component.
func newComponentRequest(
	vc *annotator_dto.VirtualComponent,
	policy generator_dto.EmissionPolicy,
	baseDir, moduleName string,
) generator_dto.GenerateRequest {
	return generator_dto.GenerateRequest{
		SourcePath:                vc.Source.SourcePath,
		OutputPath:                vc.VirtualGoFilePath,
		PackagePrefix:             "",
		PackageName:               vc.HashedName,
		BaseDir:                   baseDir,
		HashedName:                vc.HashedName,
		CanonicalGoPackagePath:    vc.CanonicalGoPackagePath,
		IsPage:                    vc.IsPage,
		VirtualInstances:          generator_dto.ConvertVirtualInstances(vc.VirtualInstances),
		CollectionName:            vc.Source.CollectionName,
		CollectionParamName:       vc.Source.CollectionParamName,
		ModuleName:                moduleName,
		VerifyGeneratedCode:       policy.VerifyGeneratedCode,
		IsEmail:                   vc.IsEmail,
		IsPdf:                     vc.IsPdf,
		EnablePrerendering:        policy.EnablePrerendering && !vc.IsEmail && !vc.IsPdf,
		EnableStaticHoisting:      policy.EnableStaticHoisting,
		StripHTMLComments:         policy.StripHTMLComments,
		EnableDwarfLineDirectives: policy.EnableDwarfLineDirectives,
		FormatGeneratedCode:       policy.FormatGeneratedCode,
	}
}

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
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code. The
// optimisation rows it selects depend on the component's kind.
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
		SourcePath:             vc.Source.SourcePath,
		OutputPath:             vc.VirtualGoFilePath,
		PackagePrefix:          "",
		PackageName:            vc.HashedName,
		BaseDir:                baseDir,
		HashedName:             vc.HashedName,
		CanonicalGoPackagePath: vc.CanonicalGoPackagePath,
		IsPage:                 vc.IsPage,
		VirtualInstances:       convertVirtualInstances(vc.VirtualInstances),
		CollectionName:         vc.Source.CollectionName,
		CollectionParamName:    vc.Source.CollectionParamName,
		ModuleName:             moduleName,
		IsEmail:                vc.IsEmail,
		IsPdf:                  vc.IsPdf,
		I18nEnabled:            false,
		Policy:                 policy,
	}
}

// convertVirtualInstances translates annotator-side virtual page instances into the
// emitter-side data type.
//
// Callers that skip this conversion will silently produce BuildAST functions that never
// populate r's CollectionData, leaving piko.GetData[T] to return zero values.
//
// Takes instances ([]annotator_dto.VirtualPageInstance) which is the input slice from the
// annotator stage.
//
// Returns []generator_dto.VirtualPageInstanceData which mirrors instances, or nil when no
// instances exist so the emitter's gate stays intact for non-collection pages.
func convertVirtualInstances(instances []annotator_dto.VirtualPageInstance) []generator_dto.VirtualPageInstanceData {
	if len(instances) == 0 {
		return nil
	}
	result := make([]generator_dto.VirtualPageInstanceData, len(instances))
	for index, instance := range instances {
		result[index] = generator_dto.VirtualPageInstanceData{
			Slug:         instance.Slug,
			InitialProps: instance.InitialProps,
		}
	}
	return result
}

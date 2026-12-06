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
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// Phase1ProjectionOf collects the inputs to type introspection outside the Go script.
//
// Takes component (*annotator_dto.ParsedComponent) which supplies the template inputs, or
// is nil for the zero projection.
//
// Returns annotator_dto.Phase1Projection which describes the projection.
func Phase1ProjectionOf(component *annotator_dto.ParsedComponent) annotator_dto.Phase1Projection {
	if component == nil {
		return annotator_dto.Phase1Projection{}
	}
	return annotator_dto.Phase1Projection{
		Visibility:           component.VisibilityOverride,
		CollectionName:       component.CollectionName,
		CollectionProvider:   component.CollectionProvider,
		CollectionParamName:  component.CollectionParamName,
		ContentModulePath:    component.ContentModulePath,
		RouteSourceName:      component.RouteSourceName,
		RouteSourceParamName: component.RouteSourceParamName,
		TemplateAliases:      templateImportAliases(component),
		TemplateUseDecls:     templateUseDecls(component),
		HasCollection:        component.HasCollection,
	}
}

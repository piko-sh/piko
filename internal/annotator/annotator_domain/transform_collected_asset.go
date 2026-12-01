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
	"piko.sh/piko/internal/ast/ast_domain"
)

// recordCollectedAsset adds a node's dependency to the collection, expanded into its
// responsive variants, and annotates the node with their srcset.
//
// Takes node (*ast_domain.TemplateNode) which is the asset node that requested the
// dependency.
// Takes dependency (*annotator_dto.StaticAssetDependency) which is the node's validated
// dependency.
func (ac *assetCollectionContext) recordCollectedAsset(
	node *ast_domain.TemplateNode,
	dependency *annotator_dto.StaticAssetDependency,
) {
	variants := expandResponsiveAssets([]*annotator_dto.StaticAssetDependency{dependency}, ac.assetsConfig)
	ac.dependencies = append(ac.dependencies, variants...)
	applyNodeSrcset(node, variants, ac.pathsConfig)
}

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
	"maps"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// mergeLayers combines package maps without copying packages. A later layer takes
// precedence when paths overlap.
//
// Takes layers (...*TypeLayer) which are composed in order. Nil layers are skipped.
//
// Returns *inspector_dto.TypeData which holds new maps over the layers' packages.
func mergeLayers(layers ...*TypeLayer) *inspector_dto.TypeData {
	packageCount, fileCount := 0, 0
	for _, layer := range layers {
		if layer == nil {
			continue
		}
		packageCount += len(layer.packages)
		fileCount += len(layer.fileToPackage)
	}
	merged := &inspector_dto.TypeData{
		Packages:      make(map[string]*inspector_dto.Package, packageCount),
		FileToPackage: make(map[string]string, fileCount),
	}
	for _, layer := range layers {
		if layer == nil {
			continue
		}
		maps.Copy(merged.Packages, layer.packages)
		maps.Copy(merged.FileToPackage, layer.fileToPackage)
	}
	return merged
}

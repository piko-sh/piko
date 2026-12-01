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

package pagecontract_domain

import (
	"context"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

// ManifestProviderPort loads a project manifest for its consumers.
type ManifestProviderPort interface {
	// Load retrieves the manifest from the underlying source.
	//
	// Returns *pagecontract_dto.Manifest which contains the loaded manifest data.
	// Returns error when the manifest cannot be loaded.
	Load(ctx context.Context) (*pagecontract_dto.Manifest, error)
}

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

package bootstrap

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

// newAssetPipeline builds the pipeline that registers asset profiles derived from
// templates.
//
// Returns *lifecycle_domain.AssetPipelineOrchestrator which processes asset manifests.
// Returns error when the registry service, resolver or asset reader cannot be obtained.
func (c *Container) newAssetPipeline(ctx context.Context) (*lifecycle_domain.AssetPipelineOrchestrator, error) {
	registryService, err := c.GetRegistryService()
	if err != nil {
		return nil, fmt.Errorf("getting registry service: %w", err)
	}

	resolver, err := c.GetResolver()
	if err != nil {
		return nil, fmt.Errorf("getting resolver: %w", err)
	}

	reader, err := c.createCoordinatorFSReader()
	if err != nil {
		return nil, fmt.Errorf("getting asset byte reader: %w", err)
	}

	return lifecycle_domain.NewAssetPipelineOrchestrator(registryService, c.GetAssetsConfig(), resolver, reader,
		c.imageVariantOptions(ctx)...), nil
}

// imageVariantOptions defers responsive image variants to request time when the build
// cannot transform images.
//
// Returns []lifecycle_domain.AssetPipelineOption which configures the asset pipeline.
func (c *Container) imageVariantOptions(ctx context.Context) []lifecycle_domain.AssetPipelineOption {
	service, err := c.GetCapabilityService()
	if err != nil {
		return nil
	}
	checker, ok := service.(interface{ Has(name string) bool })
	if !ok || checker.Has(capabilities_dto.CapabilityImageTransform.String()) {
		return nil
	}
	_, l := logger_domain.From(ctx, log)
	l.Notice(ctx, "No image provider is registered for this build; responsive image variants will be generated when first requested")
	return []lifecycle_domain.AssetPipelineOption{lifecycle_domain.WithImageVariantsOnDemand()}
}

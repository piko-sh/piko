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

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/safedisk"
)

// websiteConfigCheckingManifestProvider warns when a loaded manifest uses different
// website settings.
type websiteConfigCheckingManifestProvider struct {
	// inner loads the manifest.
	inner pagecontract_domain.ManifestProviderPort

	// fingerprint identifies the website configuration the server resolved.
	fingerprint string
}

// Load loads the manifest and compares its website configuration fingerprint.
//
// Returns *pagecontract_dto.Manifest which is the loaded manifest.
// Returns error when the inner provider fails.
func (p *websiteConfigCheckingManifestProvider) Load(ctx context.Context) (*pagecontract_dto.Manifest, error) {
	ctx, l := logger_domain.From(ctx, log)
	manifest, err := p.inner.Load(ctx)
	if err != nil {
		return nil, err
	}
	if manifest.WebsiteConfigFingerprint != p.fingerprint {
		l.Warn(ctx, "The website configuration differs from the one the manifest was generated with; "+
			"locale routes follow the manifest until the project is generated again",
			logger_domain.String("manifest_fingerprint", manifest.WebsiteConfigFingerprint),
			logger_domain.String("runtime_fingerprint", p.fingerprint))
	}
	return manifest, nil
}

// resolveWebsiteConfig returns the website configuration and its fingerprint.
//
// WithWebsiteConfig takes precedence over config.json in the project root. Without
// either, the configuration is empty.
//
// Returns config.WebsiteConfig which is the resolved configuration.
// Returns string which is its fingerprint.
// Returns error when the project root cannot be opened, config.json cannot be read, is
// too large or cannot be parsed, or the configuration is invalid.
func (c *Container) resolveWebsiteConfig(ctx context.Context) (config.WebsiteConfig, string, error) {
	websiteConfig, err := c.readWebsiteConfig(ctx)
	if err != nil {
		return config.WebsiteConfig{}, "", err
	}
	fingerprint, err := config_domain.WebsiteConfigFingerprint(websiteConfig)
	if err != nil {
		return config.WebsiteConfig{}, "", err
	}
	return websiteConfig, fingerprint, nil
}

// readWebsiteConfig reads the programmatic configuration or config.json.
//
// Returns config.WebsiteConfig which is the resolved configuration.
// Returns error when config.json cannot be read or either configuration is invalid.
func (c *Container) readWebsiteConfig(ctx context.Context) (config.WebsiteConfig, error) {
	if c.websiteConfigOverride != nil {
		return config_domain.ResolveWebsiteConfig(ctx, c.websiteConfigOverride, nil)
	}
	projectRoot, err := c.createSandbox("website config", deref(c.serverConfig.Paths.BaseDir, "."), safedisk.ModeReadOnly)
	if err != nil {
		return config.WebsiteConfig{}, fmt.Errorf("opening the project root for %s: %w", config_domain.WebsiteConfigFileName, err)
	}
	defer func() { _ = projectRoot.Close() }()
	var options []config_domain.WebsiteConfigOption
	if c.websiteConfigMaxBytes > 0 {
		options = append(options, config_domain.WithWebsiteConfigMaxBytes(c.websiteConfigMaxBytes))
	}
	return config_domain.ResolveWebsiteConfig(ctx, nil, projectRoot, options...)
}

// checkWebsiteConfigFingerprint wraps a manifest provider to warn when the build and
// startup configurations differ.
//
// Takes provider (pagecontract_domain.ManifestProviderPort) which loads the manifest.
//
// Returns pagecontract_domain.ManifestProviderPort which loads through provider and warns
// on a different configuration.
func (c *Container) checkWebsiteConfigFingerprint(provider pagecontract_domain.ManifestProviderPort) pagecontract_domain.ManifestProviderPort {
	return &websiteConfigCheckingManifestProvider{inner: provider, fingerprint: c.websiteConfigFingerprint}
}

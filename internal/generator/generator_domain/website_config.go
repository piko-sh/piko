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
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/config/config_domain"
)

var (
	// ErrInvalidWebsiteConfig reports an unsafe locale code or an unknown i18n routing
	// strategy.
	ErrInvalidWebsiteConfig = config_domain.ErrInvalidWebsiteConfig
)

// WithWebsiteConfig gives the generator the website configuration bootstrap resolved for
// the process, so the manifest's locale route patterns follow it.
//
// Without it the generator builds every page with the default locale only, as for a
// website configuration that lists no locales.
//
// Takes websiteConfig (config.WebsiteConfig) which is the resolved configuration.
//
// Returns GeneratorServiceOption which configures the service.
func WithWebsiteConfig(websiteConfig config.WebsiteConfig) GeneratorServiceOption {
	return func(o *generatorServiceOptions) {
		o.websiteConfig = websiteConfig
	}
}

// WithWebsiteConfigFingerprint records the fingerprint of the website configuration
// bootstrap resolved in every manifest the generator builds, so the server can warn when
// it starts with a different configuration.
//
// Takes fingerprint (string) which is config_domain.WebsiteConfigFingerprint of the
// resolved configuration.
//
// Returns GeneratorServiceOption which configures the service.
func WithWebsiteConfigFingerprint(fingerprint string) GeneratorServiceOption {
	return func(o *generatorServiceOptions) {
		o.websiteConfigFingerprint = fingerprint
	}
}

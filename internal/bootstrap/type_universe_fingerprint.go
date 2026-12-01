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

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

// typeUniverseFingerprinter computes the inspector's type universe fingerprint for the
// coordinator's Tier-1 key.
type typeUniverseFingerprinter struct {
	// factory opens the sandbox for reading go.mod and go.sum, defaulting to the project
	// base directory.
	factory safedisk.Factory

	// options configures the fingerprint's limits.
	options []inspector_domain.FingerprintOption

	// config is the inspector configuration the fingerprint covers.
	config inspector_dto.Config
}

// TypeUniverseFingerprint returns the current fingerprint.
//
// Returns string which is the digest.
// Returns error when the inputs cannot be read.
func (f typeUniverseFingerprinter) TypeUniverseFingerprint(ctx context.Context) (string, error) {
	return inspector_domain.TypeUniverseFingerprint(ctx, f.config, f.factory, f.options...)
}

// newTypeUniverseFingerprinter constructs a fingerprinter from the type inspector's
// loading settings.
//
// Returns typeUniverseFingerprinter which computes the fingerprint.
func (c *Container) newTypeUniverseFingerprinter() typeUniverseFingerprinter {
	factory, err := c.GetSandboxFactory()
	if err != nil {
		_, l := logger_domain.From(c.GetAppContext(), log)
		l.Warn("Sandbox factory unavailable; the type universe fingerprint reads module files through a sandbox rooted at the project",
			logger_domain.Error(err))
		factory = nil
	}
	return typeUniverseFingerprinter{factory: factory, config: c.typeInspectorConfig(""), options: c.typeUniverseFingerprintOptions()}
}

// typeUniverseFingerprintOptions returns the fingerprint options both the coordinator's
// key and the type builder's key use, so they agree on the walk limit.
//
// Returns []inspector_domain.FingerprintOption which is empty with the defaults.
func (c *Container) typeUniverseFingerprintOptions() []inspector_domain.FingerprintOption {
	if c.typeUniverseMaxReplaceTargetEntriesOverride <= 0 {
		return nil
	}
	return []inspector_domain.FingerprintOption{inspector_domain.WithMaxReplaceTargetEntries(c.typeUniverseMaxReplaceTargetEntriesOverride)}
}

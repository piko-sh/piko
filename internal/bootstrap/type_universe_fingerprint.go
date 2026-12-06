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
)

// typeUniverseFingerprinter computes module keys using the shared fingerprint and loader
// configuration.
type typeUniverseFingerprinter struct {
	// fingerprinter is the process's single universe key owner.
	fingerprinter *inspector_domain.UniverseFingerprinter

	// config produces the loader configuration for a module.
	config func(baseDir, moduleName string) inspector_dto.Config
}

// UniverseKey returns the type universe key of a module.
//
// Takes baseDir (string) which is the module root.
// Takes moduleName (string) which is the module path.
//
// Returns inspector_dto.UniverseKey which identifies the type universe.
// Returns error when the inputs cannot be read.
func (f typeUniverseFingerprinter) UniverseKey(ctx context.Context, baseDir string, moduleName string) (inspector_dto.UniverseKey, error) {
	return f.fingerprinter.UniverseKey(ctx, f.config(baseDir, moduleName))
}

// newTypeUniverseFingerprinter returns the coordinator's port over the shared
// fingerprinter.
//
// Returns typeUniverseFingerprinter which computes universe keys.
func (c *Container) newTypeUniverseFingerprinter() typeUniverseFingerprinter {
	return typeUniverseFingerprinter{fingerprinter: c.getUniverseFingerprinter(), config: c.typeInspectorConfig}
}

// getUniverseFingerprinter returns the fingerprint cache shared by the coordinator and
// type builder.
//
// Returns *inspector_domain.UniverseFingerprinter which is created on first use.
func (c *Container) getUniverseFingerprinter() *inspector_domain.UniverseFingerprinter {
	c.universeFingerprinterOnce.Do(func() {
		factory, err := c.GetSandboxFactory()
		if err != nil {
			ctx, l := logger_domain.From(c.GetAppContext(), log)
			l.Warn(ctx, "Sandbox factory unavailable; the type universe fingerprint reads module files through a sandbox rooted at each module",
				logger_domain.Error(err))
			factory = nil
		}
		options := append(c.typeUniverseFingerprintOptions(),
			inspector_domain.WithReplaceTargetVersions(containerReplaceTargetVersions{container: c}))
		c.universeFingerprinter = inspector_domain.NewUniverseFingerprinter(factory, options...)
	})
	return c.universeFingerprinter
}

// typeUniverseFingerprintOptions returns the fingerprint options of the shared
// fingerprinter.
//
// Returns []inspector_domain.FingerprintOption which is empty with the defaults.
func (c *Container) typeUniverseFingerprintOptions() []inspector_domain.FingerprintOption {
	if c.typeUniverseMaxReplaceTargetEntriesOverride <= 0 {
		return nil
	}
	return []inspector_domain.FingerprintOption{inspector_domain.WithMaxReplaceTargetEntries(c.typeUniverseMaxReplaceTargetEntriesOverride)}
}

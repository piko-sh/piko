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
package registry_schema

import (
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

func FuzzDecodeProfileSettings(f *testing.F) {
	sealed, err := EncodeProfileSettings(&registry_dto.DesiredProfile{})
	require.NoError(f, err)
	view, err := artefact_meta_pwk.OpenProfileSettingsLatest(sealed, nil)
	require.NoError(f, err)
	unsealed, err := artefact_meta_pwk.EncodeProfileSettings(nil, new(view.Decode()), wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, sealed, unsealed)

	f.Fuzz(func(t *testing.T, data []byte) {
		var profile registry_dto.DesiredProfile
		_ = DecodeProfileSettings(data, &profile)
		if opened, openErr := artefact_meta_pwk.OpenProfileSettingsLatest(data, pwkframe.EmbeddedLimits()); openErr == nil {
			_ = opened.Decode()
		}
	})
}

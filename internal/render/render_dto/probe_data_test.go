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

package render_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProbeData_AcquireResetAndRelease(t *testing.T) {
	t.Parallel()

	probe := AcquireProbeData()
	require.NotNil(t, probe)

	probe.ComponentMetadata = map[string]*ComponentMetadata{
		"hero": {TagName: "hero"},
	}
	probe.CaptchaScripts = map[string]*CaptchaScriptProbeData{
		"turnstile": {
			InitScriptServePath: "/_piko/captcha/init.js",
			SDKScriptURLs:       []string{"https://example.test/sdk.js"},
		},
	}

	ReleaseProbeData(probe)
	assert.Nil(t, probe.ComponentMetadata)
	assert.Nil(t, probe.CaptchaScripts)

	assert.NotPanics(t, func() { ReleaseProbeData(nil) })
}

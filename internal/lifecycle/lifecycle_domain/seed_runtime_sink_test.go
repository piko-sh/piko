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

package lifecycle_domain

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/resolver/resolver_domain"
)

func newRuntimePlanService(readOnly, production bool) *lifecycleService {
	return &lifecycleService{
		pathsConfig:           LifecyclePathsConfig{BaseDir: "/project", AssetsSourceDir: "lib"},
		fs:                    NewMockFileSystem(),
		resolver:              &resolver_domain.MockResolver{GetModuleNameFunc: func() string { return "example.org/site" }},
		registryBlobsReadOnly: readOnly,
		productionMode:        production,
	}
}

func TestRuntimeSeedPlan_DevSeedsEverything(t *testing.T) {
	t.Parallel()

	plan := newRuntimePlanService(false, false).runtimeSeedPlan()

	assert.True(t, plan.Theme)
	assert.True(t, plan.Captcha)
	assert.True(t, plan.ExternalSources)
	assert.Equal(t, runtime.GOMAXPROCS(0)*concurrencyMultiplier, plan.Workers, "workers follow the CPUs the process may use")
	assert.Equal(t, "/project", plan.BaseDir)
	assert.NotNil(t, plan.SourceFilter)
}

func TestRuntimeSeedPlan_ReadOnlyBlobsSeedOnlyCaptcha(t *testing.T) {
	t.Parallel()

	plan := newRuntimePlanService(true, false).runtimeSeedPlan()

	assert.False(t, plan.Theme, "the release already serves the theme")
	assert.False(t, plan.ExternalSources)
	assert.True(t, plan.Captcha, "the release may lack captcha scripts")
}

func TestRuntimeSeedPlan_ProductionSkipsExternalSources(t *testing.T) {
	t.Parallel()

	plan := newRuntimePlanService(false, true).runtimeSeedPlan()

	assert.True(t, plan.Theme)
	assert.False(t, plan.ExternalSources)
}

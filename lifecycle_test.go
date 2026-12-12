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

package piko

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
)

type probingLifecycleComponent struct {
	status   healthprobe_dto.Status
	panicMsg string
	checks   []healthprobe_dto.CheckType
}

func (*probingLifecycleComponent) OnStart(context.Context) error { return nil }

func (*probingLifecycleComponent) OnStop(context.Context) error { return nil }

func (*probingLifecycleComponent) Name() string { return "probing-component" }

func (c *probingLifecycleComponent) Check(_ context.Context, checkType healthprobe_dto.CheckType) healthprobe_dto.Status {
	c.checks = append(c.checks, checkType)
	if c.panicMsg != "" {
		panic(c.panicMsg)
	}
	return c.status
}

func TestLifecycleProbeAdapter_ReportsComponentHealth(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		component   *probingLifecycleComponent
		withProbe   bool
		checkType   healthprobe_dto.CheckType
		wantState   healthprobe_dto.State
		wantMessage string
	}{
		{
			name:        "a component without a probe is alive",
			component:   &probingLifecycleComponent{},
			checkType:   healthprobe_dto.CheckTypeLiveness,
			wantState:   healthprobe_dto.StateHealthy,
			wantMessage: "no custom health check provided",
		},
		{
			name:        "a component without a probe is degraded for readiness",
			component:   &probingLifecycleComponent{},
			checkType:   healthprobe_dto.CheckTypeReadiness,
			wantState:   healthprobe_dto.StateDegraded,
			wantMessage: "does not provide readiness check",
		},
		{
			name:        "a probe's own status is returned",
			component:   &probingLifecycleComponent{status: healthprobe_dto.Status{Name: "probing-component", State: healthprobe_dto.StateHealthy, Message: "all good"}},
			withProbe:   true,
			checkType:   healthprobe_dto.CheckTypeReadiness,
			wantState:   healthprobe_dto.StateHealthy,
			wantMessage: "all good",
		},
		{
			name:        "a panicking probe is unhealthy",
			component:   &probingLifecycleComponent{panicMsg: "probe exploded"},
			withProbe:   true,
			checkType:   healthprobe_dto.CheckTypeLiveness,
			wantState:   healthprobe_dto.StateUnhealthy,
			wantMessage: "panicked",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			adapter := &lifecycleProbeAdapter{component: testCase.component}
			if testCase.withProbe {
				adapter.probe = testCase.component
			}

			status := adapter.Check(t.Context(), testCase.checkType)

			assert.Equal(t, "probing-component", adapter.Name())
			assert.Equal(t, testCase.wantState, status.State)
			assert.Contains(t, status.Message, testCase.wantMessage)
			if testCase.withProbe {
				assert.Equal(t, []healthprobe_dto.CheckType{testCase.checkType}, testCase.component.checks)
			} else {
				assert.Empty(t, testCase.component.checks)
			}
		})
	}
}

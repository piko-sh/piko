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

package analytics_collector_grpcpwk

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/wdk/analytics"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
)

func TestAnalyticsKindMapsEventTypes(t *testing.T) {
	assert.Equal(t, telemetry_grpcpwk.AnalyticsKindPageView, analyticsKind(analytics.EventPageView))
	assert.Equal(t, telemetry_grpcpwk.AnalyticsKindAction, analyticsKind(analytics.EventAction))
	assert.Equal(t, telemetry_grpcpwk.AnalyticsKindCustom, analyticsKind(analytics.EventCustom))
	assert.Equal(t, telemetry_grpcpwk.AnalyticsKindUnspecified, analyticsKind(analytics.EventType(99)))
}

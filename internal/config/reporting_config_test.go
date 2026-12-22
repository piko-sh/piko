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

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReportingConfig_BuildHeader(t *testing.T) {
	t.Parallel()

	endpoints := []ReportingEndpoint{
		{Name: "csp-violations", URL: "https://example.com/csp"},
		{Name: "deprecations", URL: "https://example.com/deprecations"},
	}

	testCases := []struct {
		name   string
		want   string
		config ReportingConfig
	}{
		{
			name:   "unset enabled flag sends no header",
			config: ReportingConfig{Enabled: nil, Endpoints: endpoints},
			want:   "",
		},
		{
			name:   "disabled sends no header",
			config: ReportingConfig{Enabled: new(false), Endpoints: endpoints},
			want:   "",
		},
		{
			name:   "enabled without endpoints sends no header",
			config: ReportingConfig{Enabled: new(true), Endpoints: nil},
			want:   "",
		},
		{
			name:   "enabled lists every endpoint in order",
			config: ReportingConfig{Enabled: new(true), Endpoints: endpoints},
			want:   `csp-violations="https://example.com/csp", deprecations="https://example.com/deprecations"`,
		},
		{
			name: "endpoints without a name or URL are left out",
			config: ReportingConfig{Enabled: new(true), Endpoints: []ReportingEndpoint{
				{Name: "", URL: "https://example.com/unnamed"},
				{Name: "no-url", URL: ""},
				{Name: "kept", URL: "https://example.com/kept"},
			}},
			want: `kept="https://example.com/kept"`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, testCase.config.BuildHeader())
		})
	}
}

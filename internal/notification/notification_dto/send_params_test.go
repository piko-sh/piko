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

package notification_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSendParamsClone_CopiesMapsAndSlices(t *testing.T) {
	t.Parallel()

	original := &SendParams{
		Content: NotificationContent{
			Fields:       map[string]string{"host": "a"},
			TemplateData: map[string]any{"count": 1},
			Title:        "title",
		},
		ProviderOptions: map[string]any{"channel": "#ops"},
		Providers:       []string{"slack"},
	}

	clone := original.Clone()
	require.NotNil(t, clone)
	assert.Equal(t, original, clone)

	clone.Content.Fields["host"] = "b"
	clone.Content.TemplateData["count"] = 2
	clone.ProviderOptions["channel"] = "#dev"
	clone.Providers[0] = "discord"

	assert.Equal(t, "a", original.Content.Fields["host"])
	assert.Equal(t, 1, original.Content.TemplateData["count"])
	assert.Equal(t, "#ops", original.ProviderOptions["channel"])
	assert.Equal(t, []string{"slack"}, original.Providers)
}

func TestSendParamsClone_Nil(t *testing.T) {
	t.Parallel()

	var params *SendParams
	assert.Nil(t, params.Clone())
}

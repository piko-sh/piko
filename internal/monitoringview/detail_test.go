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

package monitoringview

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewDetailRowIsNotAStatus(t *testing.T) {
	row := NewDetailRow("Port", "8080")

	assert.Equal(t, DetailRow{Label: "Port", Value: "8080"}, row)
	assert.False(t, row.IsStatus)
}

func TestNewDetailSectionHasNoSubSections(t *testing.T) {
	rows := []DetailRow{NewDetailRow("Name", "cache")}

	section := NewDetailSection("PROVIDER", rows)

	assert.Equal(t, "PROVIDER", section.Heading)
	assert.Equal(t, rows, section.Rows)
	assert.Nil(t, section.SubSections)
}

func TestWithoutHeaderBlanksOnlyTheHeader(t *testing.T) {
	body := DetailBody{
		Title:    "Cache",
		Subtitle: "otter",
		Sections: []DetailSection{NewDetailSection("STATS", nil)},
	}

	stripped := body.WithoutHeader()

	assert.Empty(t, stripped.Title)
	assert.Empty(t, stripped.Subtitle)
	assert.Equal(t, body.Sections, stripped.Sections)
	assert.Equal(t, "Cache", body.Title)
}

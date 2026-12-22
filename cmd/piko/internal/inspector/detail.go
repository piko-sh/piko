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

package inspector

import (
	"piko.sh/piko/internal/monitoringview"
)

// DetailRow is one label and value pair of a detail view.
type DetailRow = monitoringview.DetailRow

// DetailSection is a group of detail rows with an optional heading.
type DetailSection = monitoringview.DetailSection

// DetailBody is the whole content of a detail view.
type DetailBody = monitoringview.DetailBody

// NewDetailRow returns a detail row with the given label and value.
//
// Takes label (string) which is the dim left-hand cell.
// Takes value (string) which is the value shown beside it.
//
// Returns DetailRow which holds the label and value.
func NewDetailRow(label, value string) DetailRow {
	return monitoringview.NewDetailRow(label, value)
}

// NewDetailSection returns a detail section with the given heading and rows.
//
// Takes heading (string) which is the heading, or "" for none.
// Takes rows ([]DetailRow) which are the section's rows.
//
// Returns DetailSection which holds the heading and rows.
func NewDetailSection(heading string, rows []DetailRow) DetailSection {
	return monitoringview.NewDetailSection(heading, rows)
}

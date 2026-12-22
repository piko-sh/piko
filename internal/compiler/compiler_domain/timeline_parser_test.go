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

package compiler_domain

import (
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/htmllexer"
)

func TestParseTimeline_ForeignContent(t *testing.T) {
	testCases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "closed svg between actions",
			content: `<piko:at time="0"><piko:show ref="a"></piko:show></piko:at><svg><text>1 < 2 isn't</text></svg><piko:at time="1"><piko:hide ref="a"></piko:hide></piko:at>`,
			want:    `[{"action":"show","ref":"a","time":0},{"action":"hide","ref":"a","time":1}]`,
		},
		{
			name:    "unterminated svg keeps the actions before it",
			content: `<piko:at time="0"><piko:show ref="a"></piko:show></piko:at><svg><piko:at time="1"><piko:hide ref="a"></piko:hide></piko:at>`,
			want:    `[{"action":"show","ref":"a","time":0}]`,
		},
		{
			name:    "only an unterminated svg",
			content: `<svg><rect/>`,
			want:    `[]`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTimeline(tc.content)

			require.NoError(t, err)
			assert.JSONEq(t, tc.want, got)
		})
	}
}

func TestFinishTimeline(t *testing.T) {
	actions := []timelineAction{{Action: "show", Ref: "a", Time: 1}}

	testCases := []struct {
		err     error
		name    string
		want    string
		wantErr bool
	}{
		{name: "no error", err: nil, want: `[{"action":"show","ref":"a","time":1}]`},
		{name: "end of input", err: io.EOF, want: `[{"action":"show","ref":"a","time":1}]`},
		{name: "unterminated foreign content", err: htmllexer.ErrUnterminatedForeignContent, want: `[{"action":"show","ref":"a","time":1}]`},
		{name: "other lexer error", err: errors.New("broken input"), wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := finishTimeline(tc.err, actions)

			if tc.wantErr {
				require.ErrorIs(t, err, tc.err)
				assert.Empty(t, got)

				return
			}

			require.NoError(t, err)
			assert.JSONEq(t, tc.want, got)
		})
	}
}

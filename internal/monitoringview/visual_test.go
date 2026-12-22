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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateVisualSessionLinkRefusesUnsafeLinks(t *testing.T) {
	for _, link := range []string{
		"https://example.test/#token",
		"https://localhost/#token",
		"http://user:pass@localhost/",
		"http://0.0.0.0:4/",
		"http://192.0.2.1:4/",
		"http://example.test:4/",
		"http://localhost:4/?q=token",
		"http://localhost:4/?",
		"javascript:alert(1)",
		"http://[::1",
		"http:localhost",
		"",
		"http://localhost/" + strings.Repeat("a", maxVisualSessionLinkLength),
	} {
		t.Run(link, func(t *testing.T) {
			assert.Empty(t, ValidateVisualSessionLink(link))
		})
	}
}

func TestValidateVisualSessionLinkKeepsLocalLinks(t *testing.T) {
	for _, link := range []string{
		"http://127.0.0.1:1234/#token",
		"http://localhost:1234/session",
		"http://[::1]:1234/#token",
		"http://127.8.9.10/",
	} {
		t.Run(link, func(t *testing.T) {
			assert.Equal(t, link, ValidateVisualSessionLink(link))
		})
	}
}

func TestVisualSessionLinkReadsTheEnvironment(t *testing.T) {
	t.Setenv(visualSessionEnvironmentVariable, "http://127.0.0.1:1234/#token")
	assert.Equal(t, "http://127.0.0.1:1234/#token", VisualSessionLink())

	t.Setenv(visualSessionEnvironmentVariable, "https://example.test/")
	assert.Empty(t, VisualSessionLink())
}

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

package lsp_domain

import (
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/require"
)

func TestOpenTreeRetention_KeepsOpenDocumentsAndTheTrigger(t *testing.T) {
	open := documentURIForPath("/m/pages/open.pk")
	trigger := documentURIForPath("/m/pages/trigger.pk")
	ws := newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.documents = map[protocol.DocumentURI]*document{open: {}}
	})

	retention := ws.openTreeRetention(trigger)

	require.False(t, retention.KeepsEveryTree())
	require.True(t, retention.Keeps("/m/pages/open.pk"))
	require.True(t, retention.Keeps("/m/pages/trigger.pk"))
	require.False(t, retention.Keeps("/m/pages/closed.pk"))
	require.False(t, retention.Keeps("/m/partials/card.pk"))

	ws.mu.Lock()
	delete(ws.documents, open)
	ws.mu.Unlock()
	require.True(t, retention.Keeps("/m/pages/open.pk"), "the retention reads the open set of the moment the analysis started")
}

func TestOpenParseRetention_KeepsOpenDocumentsAndTheTrigger(t *testing.T) {
	open := documentURIForPath("/m/pages/open.pk")
	trigger := documentURIForPath("/m/pages/trigger.pk")
	ws := newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.documents = map[protocol.DocumentURI]*document{open: {}}
	})

	retention := ws.openParseRetention(trigger)

	require.True(t, retention.Keeps("/m/pages/open.pk"))
	require.True(t, retention.Keeps("/m/pages/trigger.pk"))
	require.False(t, retention.Keeps("/m/pages/closed.pk"))
}

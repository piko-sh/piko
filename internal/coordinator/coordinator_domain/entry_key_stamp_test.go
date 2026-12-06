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

package coordinator_domain

import (
	"maps"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func TestEntryKeyStampStampsCopiesOnceKeysArePlanned(t *testing.T) {
	t.Parallel()
	var delivered []*annotator_dto.AnnotatedComponentEvent
	stamp := newEntryKeyStamp(nil)
	sink := stamp.stampedSink(annotator_dto.AnnotatedComponentSink{
		Deliver:         func(event *annotator_dto.AnnotatedComponentEvent) { delivered = append(delivered, event) },
		FirstSourcePath: "/first.pk",
		Generation:      4,
	})
	early := &annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"}

	sink.Deliver(early)
	stamp.set(map[string]string{"page_a": "key-a"})
	sink.Deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	sink.Deliver(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_b"})

	require.Len(t, delivered, 3)
	assert.Empty(t, delivered[0].EntryKey, "an event before planning carries no key")
	assert.Equal(t, "key-a", delivered[1].EntryKey)
	assert.Empty(t, delivered[2].EntryKey, "a component without a key carries none")
	assert.Empty(t, early.EntryKey, "the annotator's event is not mutated")
	assert.Equal(t, "/first.pk", sink.FirstSourcePath)
	assert.Equal(t, uint64(4), sink.Generation)
	var nilStamp *entryKeyStamp
	assert.Empty(t, nilStamp.keyOf("page_a"))
}

type entryKeyEvents struct {
	keys map[string]string
	mu   sync.Mutex
}

func (e *entryKeyEvents) deliver(event *annotator_dto.AnnotatedComponentEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.keys[event.HashedName] = event.EntryKey
}

func (h *entryReuseHarness) buildWithKeys(t *testing.T, service *coordinatorService) (*annotator_dto.ProjectAnnotationResult, map[string]string) {
	t.Helper()
	events := &entryKeyEvents{keys: map[string]string{}}
	request := coordinator_dto.NewFullBuild(h.entries, "entry-key-test").
		WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{Deliver: events.deliver}).BuildRequest()
	prepared, err := service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	result, err := service.executeBuild(t.Context(), prepared.inputHash, request, prepared.loadContents, prepared.snapshot)
	require.NoError(t, err)
	return result, events.keys
}

func TestEntryKeysReachTheResultAndTheEventsAndAreStableAcrossProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)

	cold, events := harness.buildWithKeys(t, harness.newCoordinator())
	require.Len(t, cold.EntryKeys, 3)
	for hashedName, key := range cold.EntryKeys {
		assert.NotEmpty(t, key, hashedName)
		assert.Equal(t, key, events[hashedName], "the event of %s carries the result's key", hashedName)
	}

	fresh, _ := harness.buildWithKeys(t, harness.newCoordinator())
	assert.Equal(t, cold.EntryKeys, fresh.EntryKeys, "a fresh coordinator derives the same keys")

	service := harness.newCoordinator()
	harness.buildWithKeys(t, service)
	harness.reader.edit(t, filepath.Join(harness.baseDir, "about.pk"), "<p>This is the about page.</p>", "<p>Edited about page.</p>")
	edited, editedEvents := harness.buildWithKeys(t, service)
	changed := changedKeys(cold.EntryKeys, edited.EntryKeys)
	require.Len(t, changed, 1, "a page edit changes only that page's key")
	for hashedName := range changed {
		assert.Equal(t, edited.EntryKeys[hashedName], editedEvents[hashedName], "the re-annotated page's event carries its new key")
	}

	harness.reader.edit(t, filepath.Join(harness.baseDir, "partials", "header.pk"), "<strong>{{ props.Title }}</strong>", "<em>{{ props.Title }}</em>")
	partialEdit, _ := harness.buildWithKeys(t, service)
	assert.Len(t, changedKeys(edited.EntryKeys, partialEdit.EntryKeys), 3, "a partial edit changes the partial's key and every importer's")
}

func changedKeys(before, after map[string]string) map[string]struct{} {
	changed := map[string]struct{}{}
	for hashedName := range maps.Keys(after) {
		if before[hashedName] != after[hashedName] {
			changed[hashedName] = struct{}{}
		}
	}
	return changed
}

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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

const (
	notificationWait = 10 * time.Second
)

func nextNotification(t *testing.T, notifications <-chan BuildNotification) BuildNotification {
	t.Helper()
	timer := time.NewTimer(notificationWait)
	defer timer.Stop()
	select {
	case notification := <-notifications:
		return notification
	case <-timer.C:
		require.FailNow(t, "no build notification arrived")
		return BuildNotification{}
	}
}

func TestOneShotBuild_IsNeitherCachedRecordedNorPublished(t *testing.T) {
	h := newTestHarness(t)
	defer h.service.Shutdown(t.Context())
	h.cache.getError = ErrCacheMiss
	notifications, unsubscribe := h.service.Subscribe("one-shot-test")
	defer unsubscribe()

	result, err := h.service.GetOrBuildProject(t.Context(), coordinator_dto.NewOneShotBuild(h.entryPoints, "one-shot"))

	require.NoError(t, err)
	assert.Same(t, h.annotator.ResultToReturn, result, "the caller receives the result")
	assert.Zero(t, h.cache.setCalls, "a used-once result is not written to the Tier 2 cache")
	_, recorded := h.service.GetLastSuccessfulBuild()
	assert.False(t, recorded, "a used-once result is not the last result")
	assert.Equal(t, stateReady, h.service.GetStatus().State)

	kept, err := h.service.GetOrBuildProject(t.Context(), coordinator_dto.NewFullBuild(h.entryPoints, "kept"))
	require.NoError(t, err)
	assert.Equal(t, 1, h.cache.setCalls, "a kept result is cached")
	last, recorded := h.service.GetLastSuccessfulBuild()
	require.True(t, recorded)
	assert.Same(t, kept, last)
	assert.Equal(t, "kept", nextNotification(t, notifications).CausationID, "the used-once build published nothing before the kept one")
}

func TestBuildRequestSignature_NeverCoalescesAUsedOnceRequest(t *testing.T) {
	t.Parallel()

	entries := []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}
	firstKept := coordinator_dto.NewFullBuild(entries, "a").BuildRequest()
	secondKept := coordinator_dto.NewFullBuild(entries, "b").BuildRequest()
	firstOnce := coordinator_dto.NewOneShotBuild(entries, "a").BuildRequest()
	secondOnce := coordinator_dto.NewOneShotBuild(entries, "b").BuildRequest()

	assert.Equal(t, buildRequestSignature(firstKept), buildRequestSignature(secondKept))
	assert.NotEqual(t, buildRequestSignature(firstOnce), buildRequestSignature(secondOnce))
	assert.NotEqual(t, buildRequestSignature(firstKept), buildRequestSignature(firstOnce))
	assert.Equal(t, buildRequestSignature(firstOnce), buildRequestSignature(firstOnce), "a request keeps its own signature")
	assert.Equal(t, requestFingerprint(firstKept), requestFingerprint(firstOnce), "entry-result keys are shared with kept builds")
}

func TestTreeRetentionOptions_AUsedOnceBuildReleasesEveryTreeItsSinkConsumes(t *testing.T) {
	t.Parallel()

	sink := annotator_dto.AnnotatedComponentSink{Deliver: func(*annotator_dto.AnnotatedComponentEvent) {}, FirstSourcePath: "", Generation: 0}
	withSink := coordinator_dto.NewOneShotBuild(nil, "once").WithAnnotatedComponentSink(sink).BuildRequest()
	withoutSink := coordinator_dto.NewOneShotBuild(nil, "once").BuildRequest()
	kept := coordinator_dto.NewFullBuild(nil, "kept").WithAnnotatedComponentSink(sink).BuildRequest()

	assert.Len(t, treeRetentionOptions(withSink), 1)
	assert.Empty(t, treeRetentionOptions(withoutSink), "without a sink nothing would consume the trees")
	assert.Empty(t, treeRetentionOptions(kept))
	assert.False(t, keepsResult(withSink))
	assert.True(t, keepsResult(kept))
}

func TestEagerEntryPersister_PersistsOnlyEntriesWithDurableKeys(t *testing.T) {
	t.Parallel()

	var stored []string
	persister := &eagerEntryPersister{store: func(key string, _ *annotator_dto.AnnotatedComponentEvent) { stored = append(stored, key) }}
	event := func(hashedName string) *annotator_dto.AnnotatedComponentEvent {
		return &annotator_dto.AnnotatedComponentEvent{Result: &annotator_dto.AnnotationResult{}, HashedName: hashedName}
	}

	persister.persist(event("page_a"))
	persister.setKeys(entryKeySet{keys: map[string]string{"page_a": "key-a"}, durable: false})
	persister.persist(event("page_a"))
	persister.setKeys(entryKeySet{keys: map[string]string{"page_a": "key-a"}, durable: true})
	persister.persist(event("page_a"))
	persister.persist(event("page_b"))
	persister.persist(&annotator_dto.AnnotatedComponentEvent{HashedName: "page_a"})
	persister.persist(nil)

	assert.Equal(t, []string{"key-a"}, stored)
	assert.NotPanics(t, func() {
		var none *eagerEntryPersister
		none.setKeys(entryKeySet{})
		none.persist(event("page_a"))
	})
}

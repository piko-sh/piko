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

package cache_invalidation_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	welcomeEmailRelPath = "emails/welcome.pk"
	welcomeEmailMarkerA = "WELCOME EMAIL VERSION ONE"
	welcomeEmailMarkerB = "WELCOME EMAIL VERSION TWO"
)

func welcomeEmailSource(marker string) string {
	return `<template>
  <pml-container>
    <pml-row>
      <pml-col>
        <pml-p>` + marker + `</pml-p>
      </pml-col>
    </pml-row>
  </pml-container>
</template>

<script type="application/x-go">
package main

import (
	"piko.sh/piko"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
	return piko.NoResponse{}, piko.Metadata{}, nil
}
</script>
`
}

func resultHasSource(result *annotator_dto.ProjectAnnotationResult, suffix, marker string) bool {
	if result == nil {
		return false
	}
	for path, content := range result.AllSourceContents {
		if strings.HasSuffix(filepath.ToSlash(path), suffix) && strings.Contains(string(content), marker) {
			return true
		}
	}
	return false
}

func lastBuildSourceContaining(t *testing.T, server *piko.SSRServer, suffix, marker string) bool {
	t.Helper()
	coordinatorService, err := containerOf(server).GetCoordinatorService()
	require.NoError(t, err)
	result, ok := coordinatorService.GetLastSuccessfulBuild()
	return ok && resultHasSource(result, suffix, marker)
}

func TestWatchServe_GoEditKeepsErrorPageAndEmail(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping watch->serve integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	watch := setupWatchServerWithFiles(t, map[string]string{
		"pages/!404.pk":            string(custom404Source()),
		welcomeEmailRelPath:        welcomeEmailSource(welcomeEmailMarkerA),
		"pkg/greeting/greeting.go": greetingPackageSource("first greeting"),
		"pages/greet.pk":           greetingPageSource(),
	})
	defer watch.cleanup()

	status, body := doGet(t, watch.server, "/does-not-exist")
	require.Equal(t, http.StatusNotFound, status, "baseline: unknown path must be 404")
	require.Contains(t, string(body), "CUSTOM 404 PAGE", "baseline: unknown path must render the custom 404")
	require.True(t, lastBuildSourceContaining(t, watch.server, welcomeEmailRelPath, welcomeEmailMarkerA),
		"baseline: the initial build must include %s", welcomeEmailRelPath)

	require.NoError(t, os.WriteFile(filepath.Join(watch.srcDir, "pkg", "greeting", "greeting.go"),
		[]byte(greetingPackageSource("second greeting")), 0644))
	requireBodyContainsEventually(t, watch.server, "/greet", "second greeting",
		"after editing pkg/greeting/greeting.go the full rebuild must land within %s", watchPollTimeout)

	status, body = doGet(t, watch.server, "/does-not-exist")
	assert.Equal(t, http.StatusNotFound, status, "after Go edit: unknown path must still be 404")
	assert.Contains(t, string(body), "CUSTOM 404 PAGE", "after Go edit: unknown path must still render the custom 404")

	status, _ = doGet(t, watch.server, "/!404")
	assert.Equal(t, http.StatusNotFound, status, "after Go edit: the error page must not become a routable page")

	assert.True(t, lastBuildSourceContaining(t, watch.server, welcomeEmailRelPath, welcomeEmailMarkerA),
		"after Go edit: the full rebuild must still include %s", welcomeEmailRelPath)
}

func TestWatchServe_EmailEditTriggersRebuild(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping watch->serve integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	watch := setupWatchServerWithFiles(t, map[string]string{
		welcomeEmailRelPath: welcomeEmailSource(welcomeEmailMarkerA),
	})
	defer watch.cleanup()

	require.True(t, lastBuildSourceContaining(t, watch.server, welcomeEmailRelPath, welcomeEmailMarkerA),
		"baseline: the initial build must include %s", welcomeEmailRelPath)

	coordinatorService, err := containerOf(watch.server).GetCoordinatorService()
	require.NoError(t, err)
	notifications, unsubscribe := coordinatorService.Subscribe("email-edit-test")
	defer unsubscribe()

	require.NoError(t, os.WriteFile(filepath.Join(watch.srcDir, filepath.FromSlash(welcomeEmailRelPath)),
		[]byte(welcomeEmailSource(welcomeEmailMarkerB)), 0644))

	deadline := time.After(watchPollTimeout)
	for {
		select {
		case notification, ok := <-notifications:
			require.True(t, ok, "the build notification channel closed before the email edit was rebuilt")
			if resultHasSource(notification.Result, welcomeEmailRelPath, welcomeEmailMarkerB) {
				return
			}
		case <-deadline:
			require.FailNowf(t, "no rebuild", "after editing %s a rebuild must pick up the new content within %s",
				welcomeEmailRelPath, watchPollTimeout)
		}
	}
}

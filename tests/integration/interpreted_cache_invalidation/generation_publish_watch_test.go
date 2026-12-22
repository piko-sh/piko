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
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko"
)

var (
	counterPattern = regexp.MustCompile(`COUNTER (\d+)`)
)

func counterPageSource(version int) string {
	return `<template>
  <p class="counter">COUNTER ` + strconv.Itoa(version) + `</p>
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

type generationObserver struct {
	violations  []string
	lastCounter int
	sawNewPage  bool
}

func (o *generationObserver) observe(urlPath string, status int, body []byte) {
	if status >= http.StatusInternalServerError {
		o.violations = append(o.violations, fmt.Sprintf("%s answered %d", urlPath, status))
		return
	}
	switch urlPath {
	case "/counter":
		match := counterPattern.FindSubmatch(body)
		if status != http.StatusOK || match == nil {
			o.violations = append(o.violations, fmt.Sprintf("/counter answered %d without a version", status))
			return
		}
		version, _ := strconv.Atoi(string(match[1]))
		if version < o.lastCounter {
			o.violations = append(o.violations, fmt.Sprintf("/counter went back from %d to %d", o.lastCounter, version))
		}
		o.lastCounter = max(o.lastCounter, version)
	case "/newpage":
		if status == http.StatusOK {
			o.sawNewPage = true
		} else if o.sawNewPage {
			o.violations = append(o.violations, fmt.Sprintf("/newpage was routed, then answered %d", status))
		}
	}
}

func TestWatchServe_RequestsSeeWholeGenerations(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping watch->serve integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	watch := setupWatchServerWithFiles(t, map[string]string{
		"pkg/greeting/greeting.go": greetingPackageSource("greeting zero"),
		"pages/greet.pk":           greetingPageSource(),
		"pages/counter.pk":         counterPageSource(0),
	})
	defer watch.cleanup()
	requireBodyContainsEventually(t, watch.server, "/counter", "COUNTER 0", "baseline: GET /counter must render version 0")

	stop := make(chan struct{})
	observers := make([]*generationObserver, 4)
	var readers sync.WaitGroup
	stopReaders := sync.OnceFunc(func() {
		close(stop)
		readers.Wait()
	})
	defer stopReaders()
	for index := range observers {
		observer := &generationObserver{}
		observers[index] = observer
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, urlPath := range []string{"/counter", "/newpage", "/greet", "/main"} {
					status, body, err := fetch(watch.server, urlPath)
					if err != nil {
						observer.violations = append(observer.violations, err.Error())
						continue
					}
					observer.observe(urlPath, status, body)
				}
			}
		})
	}

	write := func(relPath, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(watch.srcDir, filepath.FromSlash(relPath)), []byte(content), 0644))
	}
	for version := 1; version <= 3; version++ {
		write("pages/counter.pk", counterPageSource(version))
		requireBodyContainsEventually(t, watch.server, "/counter", fmt.Sprintf("COUNTER %d", version),
			"each counter edit lands before the next, so readers see every generation")
	}
	write("pages/newpage.pk", string(newPageSource()))
	write("pkg/greeting/greeting.go", greetingPackageSource("greeting one"))
	write("pages/counter.pk", counterPageSource(4))

	requireBodyContainsEventually(t, watch.server, "/counter", "COUNTER 4", "the last counter edit must land")
	requireStatusEventually(t, watch.server, "/newpage", http.StatusOK, "the created page must become routable")
	requireBodyContainsEventually(t, watch.server, "/greet", "greeting one", "the Go package edit must land")

	stopReaders()
	for index, observer := range observers {
		assert.Empty(t, observer.violations, "reader %d saw an inconsistent generation", index)
	}
}

func TestDevInterpretedGenerateGetsFreshServices(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping dev-i rebuild integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	watch := setupWatchServerWithFiles(t, nil)
	defer watch.cleanup()

	firstCoordinator, err := containerOf(watch.server).GetCoordinatorService()
	require.NoError(t, err)
	firstAnnotator, err := containerOf(watch.server).GetAnnotatorService()
	require.NoError(t, err)

	require.NoError(t, watch.server.Generate(t.Context(), piko.RunModeDevInterpreted))

	secondCoordinator, err := containerOf(watch.server).GetCoordinatorService()
	require.NoError(t, err)
	secondAnnotator, err := containerOf(watch.server).GetAnnotatorService()
	require.NoError(t, err)

	assert.NotSame(t, firstCoordinator, secondCoordinator, "a second dev-i daemon gets its own coordinator")
	assert.NotSame(t, firstAnnotator, secondAnnotator, "a second dev-i daemon gets its own annotator")
	requireStatusEventually(t, watch.server, "/main", http.StatusOK, "the rebuilt daemon must serve /main")
}

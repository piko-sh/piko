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
	"context"
	"fmt"
	"sync"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocumentCache_GetNonExistent_ReturnsNotFound(t *testing.T) {
	cache := NewDocumentCache()

	content, found := cache.Get("file:///nonexistent.pk")

	if found {
		t.Error("expected found=false for nonexistent document")
	}
	if content != nil {
		t.Errorf("expected nil content, got %v", content)
	}
}

func TestDocumentCache_Set_StoresContent(t *testing.T) {
	cache := NewDocumentCache()
	uri := protocol.DocumentURI("file:///test.pk")
	expectedContent := []byte("<template>hello</template>")

	cache.Set(uri, expectedContent)

	content, found := cache.Get(uri)
	if !found {
		t.Error("expected found=true after Set")
	}
	if string(content) != string(expectedContent) {
		t.Errorf("expected content %q, got %q", expectedContent, content)
	}
}

func TestDocumentCache_Set_OverwritesExisting(t *testing.T) {
	cache := NewDocumentCache()
	uri := protocol.DocumentURI("file:///test.pk")
	initialContent := []byte("<template>initial</template>")
	updatedContent := []byte("<template>updated</template>")

	cache.Set(uri, initialContent)
	cache.Set(uri, updatedContent)

	content, found := cache.Get(uri)
	if !found {
		t.Error("expected found=true after Set")
	}
	if string(content) != string(updatedContent) {
		t.Errorf("expected updated content %q, got %q", updatedContent, content)
	}
}

func TestDocumentCache_Delete_RemovesEntry(t *testing.T) {
	cache := NewDocumentCache()
	uri := protocol.DocumentURI("file:///test.pk")
	content := []byte("<template>test</template>")

	cache.Set(uri, content)
	cache.Delete(uri)

	_, found := cache.Get(uri)
	if found {
		t.Error("expected found=false after Delete")
	}
}

func TestDocumentCache_Delete_NonExistent_NoError(t *testing.T) {
	cache := NewDocumentCache()

	cache.Delete("file:///nonexistent.pk")
}

func TestDocumentCache_ConcurrentSetGet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	cache := NewDocumentCache()
	uri := protocol.DocumentURI("file:///test.pk")
	const goroutines = 100
	const iterations = 1000

	var wg sync.WaitGroup

	for id := range goroutines {
		wg.Go(func() {
			for j := range iterations {
				content := fmt.Appendf(nil, "content-%d-%d", id, j)
				cache.Set(uri, content)
			}
		})
	}

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				_, _ = cache.Get(uri)
			}
		})
	}

	wg.Wait()
}

func TestDocumentCache_ConcurrentSetDelete(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	cache := NewDocumentCache()
	uri := protocol.DocumentURI("file:///test.pk")
	const goroutines = 50
	const iterations = 500

	var wg sync.WaitGroup

	for id := range goroutines {
		wg.Go(func() {
			for j := range iterations {
				content := fmt.Appendf(nil, "content-%d-%d", id, j)
				cache.Set(uri, content)
			}
		})
	}

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				cache.Delete(uri)
			}
		})
	}

	wg.Wait()
}

func TestDocumentCache_ConcurrentMultipleURIs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	cache := NewDocumentCache()
	const numURIs = 10
	const goroutinesPerURI = 20
	const iterations = 200

	uris := make([]protocol.DocumentURI, numURIs)
	for i := range numURIs {
		uris[i] = protocol.DocumentURI(fmt.Sprintf("file:///test%d.pk", i))
	}

	var wg sync.WaitGroup

	for _, uri := range uris {

		for id := range goroutinesPerURI {
			wg.Go(func() {
				for j := range iterations {
					content := fmt.Appendf(nil, "content-%d-%d", id, j)
					cache.Set(uri, content)
				}
			})
		}

		for range goroutinesPerURI {
			wg.Go(func() {
				for range iterations {
					_, _ = cache.Get(uri)
				}
			})
		}

		for range goroutinesPerURI {
			wg.Go(func() {
				for range iterations {
					cache.Delete(uri)
				}
			})
		}
	}

	wg.Wait()
}

func TestDocumentCache_GetAllURIs_Empty(t *testing.T) {
	cache := NewDocumentCache()
	uris := cache.GetAllURIs()
	if len(uris) != 0 {
		t.Errorf("expected empty, got %d URIs", len(uris))
	}
}

func TestDocumentCache_GetAllURIs_ReturnsAllStored(t *testing.T) {
	cache := NewDocumentCache()

	uri1 := protocol.DocumentURI("file:///a.pk")
	uri2 := protocol.DocumentURI("file:///b.pk")
	uri3 := protocol.DocumentURI("file:///c.pk")

	cache.Set(uri1, []byte("aaa"))
	cache.Set(uri2, []byte("bbb"))
	cache.Set(uri3, []byte("ccc"))

	uris := cache.GetAllURIs()
	if len(uris) != 3 {
		t.Fatalf("expected 3 URIs, got %d", len(uris))
	}

	found := make(map[protocol.DocumentURI]bool)
	for _, u := range uris {
		found[u] = true
	}
	for _, expected := range []protocol.DocumentURI{uri1, uri2, uri3} {
		if !found[expected] {
			t.Errorf("missing URI %s in result", expected)
		}
	}
}

func TestDocumentCache_GetAllURIs_AfterDelete(t *testing.T) {
	cache := NewDocumentCache()

	uri1 := protocol.DocumentURI("file:///a.pk")
	uri2 := protocol.DocumentURI("file:///b.pk")

	cache.Set(uri1, []byte("aaa"))
	cache.Set(uri2, []byte("bbb"))
	cache.Delete(uri1)

	uris := cache.GetAllURIs()
	if len(uris) != 1 {
		t.Fatalf("expected 1 URI after delete, got %d", len(uris))
	}
	if uris[0] != uri2 {
		t.Errorf("expected %s, got %s", uri2, uris[0])
	}
}

type recordingSourceIndex struct {
	covers           func(string) bool
	log              []string
	modules          []string
	mu               sync.Mutex
	reportsAdditions bool
}

func (*recordingSourceIndex) ChangesSince(uint64) ([]string, uint64, bool) {
	return nil, 0, false
}

func (r *recordingSourceIndex) WatchModule(_ context.Context, moduleRoot string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.modules = append(r.modules, moduleRoot)
}

func (r *recordingSourceIndex) FileChanged(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "changed "+path)
}

func (r *recordingSourceIndex) FileAddedOrRemoved(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "structural "+path)
}

func (r *recordingSourceIndex) SetCoverage(covers func(string) bool, reportsAdditions bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.covers = covers
	r.reportsAdditions = reportsAdditions
}

func TestDocumentCache_ReportsBufferEditsAndClosesToTheIndex(t *testing.T) {
	t.Parallel()

	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))
	uri := protocol.DocumentURI("file:///project/pages/index.pk")

	cache.Set(uri, []byte("one"))
	cache.Set(uri, []byte("two"))
	cache.Delete(uri)

	assert.Equal(t, []string{
		"changed /project/pages/index.pk",
		"changed /project/pages/index.pk",
		"changed /project/pages/index.pk",
	}, index.log)
}

func TestDocumentCache_ReportsWatchedChangesByKind(t *testing.T) {
	t.Parallel()

	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))

	cache.reportWatchedChanges([]*protocol.FileEvent{
		{URI: "file:///project/main.go", Type: protocol.FileChangeTypeChanged},
		{URI: "file:///project/pages/new.pk", Type: protocol.FileChangeTypeCreated},
		{URI: "file:///project/pages/old.pk", Type: protocol.FileChangeTypeDeleted},
	})

	assert.Equal(t, []string{
		"changed /project/main.go",
		"structural /project/pages/new.pk",
		"structural /project/pages/old.pk",
	}, index.log)
}

func TestDocumentCache_DeclaresCoverageOnlyForWatchedSources(t *testing.T) {
	t.Parallel()

	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))

	cache.declareWatchedCoverage(1, []string{"/project", "/second/"})

	require.NotNil(t, index.covers)
	assert.True(t, index.reportsAdditions)
	assert.True(t, index.covers("/project/pages/index.pk"))
	assert.True(t, index.covers("/project/components/x.pkc"))
	assert.True(t, index.covers("/project/main.go"))
	assert.True(t, index.covers("/second/lib.go"))
	assert.False(t, index.covers("/project/styles/site.css"))
	assert.False(t, index.covers("/library/lib.go"), "a replace target outside the workspace folders is not watched by the client")
	assert.False(t, index.covers("/projectile/lib.go"))
}

func TestDocumentCache_WithoutAnIndexReportsNothing(t *testing.T) {
	t.Parallel()

	cache := NewDocumentCache()

	assert.NotPanics(t, func() {
		cache.Set("file:///project/pages/index.pk", []byte("x"))
		cache.reportWatchedChanges([]*protocol.FileEvent{{URI: "file:///project/main.go", Type: protocol.FileChangeTypeChanged}})
		cache.declareWatchedCoverage(1, []string{"/project"})
		cache.withdrawWatchedCoverage(1)
	})
}

func TestDocumentCache_CoverageIsKeptPerConnectionAndWithdrawnWhenItEnds(t *testing.T) {
	t.Parallel()

	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))
	first := cache.newConnectionID()
	second := cache.newConnectionID()

	cache.declareWatchedCoverage(first, []string{"/first"})
	cache.declareWatchedCoverage(second, []string{"/second"})
	require.NotNil(t, index.covers)
	assert.True(t, index.covers("/first/main.go"), "a later connection does not replace an earlier one's coverage")
	assert.True(t, index.covers("/second/main.go"))

	cache.withdrawWatchedCoverage(first)
	require.NotNil(t, index.covers)
	assert.False(t, index.covers("/first/main.go"), "an ended connection's folders are no longer vouched for")
	assert.True(t, index.covers("/second/main.go"))
	assert.True(t, index.reportsAdditions)

	cache.withdrawWatchedCoverage(second)
	assert.Nil(t, index.covers, "with no connection left the index vouches for nothing")
	assert.False(t, index.reportsAdditions)
}

func TestServerShutdownWithdrawsItsWatchedCoverage(t *testing.T) {
	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))
	server := NewServer(ServerDependencies{DocCache: cache})
	cache.declareWatchedCoverage(server.connectionID, []string{"/project"})
	require.NotNil(t, index.covers)

	require.NoError(t, server.Shutdown(t.Context()))

	assert.Nil(t, index.covers)
}

func TestDocumentCache_ADocumentStaysOpenUntilEveryConnectionClosesIt(t *testing.T) {
	t.Parallel()

	cache := NewDocumentCache()
	first := cache.newConnectionID()
	second := cache.newConnectionID()
	uri := protocol.DocumentURI("file:///project/pages/index.pk")

	cache.setForConnection(first, uri, []byte("first"))
	cache.setForConnection(second, uri, []byte("second"))

	cache.closeForConnection(first, uri)
	content, found := cache.Get(uri)
	require.True(t, found, "a document another connection holds open stays cached")
	assert.Equal(t, "second", string(content))

	cache.closeForConnection(second, uri)
	_, found = cache.Get(uri)
	assert.False(t, found, "the last close removes the document")
}

func TestDocumentCache_ReleasingAConnectionClosesOnlyItsDocuments(t *testing.T) {
	t.Parallel()

	index := &recordingSourceIndex{}
	cache := NewDocumentCache(WithSourceIndex(index))
	ending := cache.newConnectionID()
	staying := cache.newConnectionID()
	cache.setForConnection(ending, "file:///project/pages/own.pk", []byte("own"))
	cache.setForConnection(ending, "file:///project/pages/shared.pk", []byte("shared"))
	cache.setForConnection(staying, "file:///project/pages/shared.pk", []byte("shared"))
	cache.setForConnection(staying, "file:///project/pages/other.pk", []byte("other"))
	index.log = nil

	cache.releaseConnection(ending)

	_, found := cache.Get("file:///project/pages/own.pk")
	assert.False(t, found, "a document only the ending connection held is removed")
	_, found = cache.Get("file:///project/pages/shared.pk")
	assert.True(t, found, "a document another connection holds stays")
	_, found = cache.Get("file:///project/pages/other.pk")
	assert.True(t, found)
	assert.Equal(t, []string{"changed /project/pages/own.pk"}, index.log, "only the removed buffer returns to disk content")

	cache.releaseConnection(ending)
	assert.Len(t, cache.GetAllURIs(), 2, "releasing a connection twice changes nothing")
}

func TestDocumentCache_DeleteRemovesADocumentEveryConnectionHolds(t *testing.T) {
	t.Parallel()

	cache := NewDocumentCache()
	first := cache.newConnectionID()
	second := cache.newConnectionID()
	uri := protocol.DocumentURI("file:///project/pages/index.pk")
	cache.setForConnection(first, uri, []byte("x"))
	cache.setForConnection(second, uri, []byte("x"))

	cache.Delete(uri)
	cache.releaseConnection(first)

	_, found := cache.Get(uri)
	assert.False(t, found)
	assert.Empty(t, cache.owners)
}

func TestServerCloseReleasesTheConnectionsDocuments(t *testing.T) {
	t.Parallel()

	cache := NewDocumentCache()
	server := NewServer(ServerDependencies{DocCache: cache})
	other := cache.newConnectionID()
	cache.setForConnection(server.connectionID, "file:///project/pages/own.pk", []byte("own"))
	cache.setForConnection(server.connectionID, "file:///project/pages/shared.pk", []byte("shared"))
	cache.setForConnection(other, "file:///project/pages/shared.pk", []byte("shared"))

	require.NoError(t, server.Close(t.Context()))

	_, found := cache.Get("file:///project/pages/own.pk")
	assert.False(t, found)
	_, found = cache.Get("file:///project/pages/shared.pk")
	assert.True(t, found)
}

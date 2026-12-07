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

package daemon_adapters

import (
	"bytes"
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/klauspost/compress/gzip"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/capabilities/capabilities_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	oversizedTestLimit = 64
)

type streamingRecorder struct {
	header     http.Header
	firstWrite chan struct{}
	body       bytes.Buffer
	once       sync.Once
	mutex      sync.Mutex
	statusCode int
	flushes    int
}

func newStreamingRecorder() *streamingRecorder {
	return &streamingRecorder{header: make(http.Header), firstWrite: make(chan struct{})}
}

func (s *streamingRecorder) Header() http.Header { return s.header }

func (s *streamingRecorder) WriteHeader(statusCode int) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.statusCode == 0 {
		s.statusCode = statusCode
	}
}

func (s *streamingRecorder) Write(p []byte) (int, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.statusCode == 0 {
		s.statusCode = http.StatusOK
	}
	s.once.Do(func() { close(s.firstWrite) })
	return s.body.Write(p)
}

func (s *streamingRecorder) Flush() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.flushes++
}

func (s *streamingRecorder) snapshot() (int, string, int) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.statusCode, s.body.String(), s.flushes
}

func identityCompression() *capabilities_domain.MockCapabilityService {
	return &capabilities_domain.MockCapabilityService{
		ExecuteFunc: func(_ context.Context, _ string, input io.Reader, _ capabilities_domain.CapabilityParams) (io.Reader, error) {
			return input, nil
		},
	}
}

func newOversizedTestRouter(t *testing.T, renders *atomic.Int64, page http.HandlerFunc) http.Handler {
	t.Helper()
	return newCachedPageRouter(t, cachedPageRouteOptions{
		registry:     emptyStaticPageRegistry(),
		capabilities: identityCompression(),
		page: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			renders.Add(1)
			page(w, r)
		}),
		policy:       templater_dto.CachePolicy{Enabled: true, Static: true, MaxAgeSeconds: staticTestMaxAgeSeconds},
		maxPageBytes: oversizedTestLimit,
	})
}

func acceptEncodingRequest(acceptEncoding string) func(*http.Request) {
	return func(request *http.Request) {
		if acceptEncoding != "" {
			request.Header.Set("Accept-Encoding", acceptEncoding)
		}
	}
}

func TestCacheMiddleware_PagesWithinTheLimitAreCached(t *testing.T) {
	t.Parallel()

	testCases := map[string]int{
		"under the limit":      oversizedTestLimit - 1,
		"exactly at the limit": oversizedTestLimit,
		"a single byte":        1,
	}
	for name, size := range testCases {
		for _, acceptEncoding := range []string{"", "gzip"} {
			t.Run(name+"/accept-encoding="+acceptEncoding, func(t *testing.T) {
				t.Parallel()

				body := strings.Repeat("x", size)
				var renders atomic.Int64
				router := newOversizedTestRouter(t, &renders, func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(body))
				})

				recorder := serveStaticTestRequest(t, router, acceptEncodingRequest(acceptEncoding))

				assert.Equal(t, http.StatusOK, recorder.Code)
				assert.Equal(t, body, recorder.Body.String())
				assert.NotEmpty(t, recorder.Header().Get(headerETag), "a page within the limit is served as a cached result")
				assert.Equal(t, int64(1), renders.Load())
			})
		}
	}
}

func TestCacheMiddleware_OversizedPageStreamsTheSameRenderUncached(t *testing.T) {
	t.Parallel()

	head := strings.Repeat("a", oversizedTestLimit+10)
	tail := strings.Repeat("b", 3*oversizedTestLimit)
	for _, acceptEncoding := range []string{"", "gzip"} {
		t.Run("accept-encoding="+acceptEncoding, func(t *testing.T) {
			t.Parallel()

			release := make(chan struct{})
			var renders atomic.Int64
			router := newOversizedTestRouter(t, &renders, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(head))
				<-release
				_, _ = w.Write([]byte(tail))
			})

			client := newStreamingRecorder()
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, staticTestRoute, nil)
			acceptEncodingRequest(acceptEncoding)(request)
			done := make(chan struct{})
			go func() {
				defer close(done)
				router.ServeHTTP(client, request)
			}()

			awaitSignal(t, client.firstWrite, "the client never received the start of the page before the render finished")
			close(release)
			awaitSignal(t, done, "the request never finished")

			statusCode, body, flushes := client.snapshot()
			assert.Equal(t, http.StatusOK, statusCode)
			assert.Equal(t, head+tail, decodeTestBody(t, client.header.Get(headerContentEncoding), body))
			assert.Equal(t, acceptEncoding, client.header.Get(headerContentEncoding),
				"an oversized page is compressed on the fly when the client accepts it")
			assert.Positive(t, flushes)
			assert.Empty(t, client.header.Get(headerETag), "an oversized page is not served as a cached result")
			assert.Equal(t, int64(1), renders.Load(), "the page is rendered once")
		})
	}
}

func decodeTestBody(t *testing.T, contentEncoding, body string) string {
	t.Helper()
	if contentEncoding == "" {
		return body
	}
	require.Equal(t, encodingGzip, contentEncoding)
	reader, err := gzip.NewReader(strings.NewReader(body))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	return string(decoded)
}

func TestCacheMiddleware_OversizedPageIsStreamedWithoutBufferingNextTime(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("d", 2*oversizedTestLimit)
	var renders, buffered atomic.Int64
	router := newOversizedTestRouter(t, &renders, func(w http.ResponseWriter, _ *http.Request) {
		if _, isBuffered := w.(*pipeResponseWriter); isBuffered {
			buffered.Add(1)
		}
		_, _ = w.Write([]byte(body))
	})

	for _, acceptEncoding := range []string{"", "gzip"} {
		recorder := serveStaticTestRequest(t, router, acceptEncodingRequest(acceptEncoding))

		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, body, decodeTestBody(t, recorder.Header().Get(headerContentEncoding), recorder.Body.String()))
	}
	assert.Equal(t, int64(2), renders.Load())
	assert.Equal(t, int64(1), buffered.Load(), "a page known to be oversized must not be buffered again")
}

func TestCacheMiddleware_OversizedPageIsTriedAgainAfterTheRetryInterval(t *testing.T) {
	t.Parallel()

	middleware := NewCacheMiddleware(CacheMiddlewareConfig{}, &templater_domain.MockManifestStoreView{
		GetKeysFunc: func() []string { return nil },
	}, nil, nil, "")

	assert.False(t, middleware.isKnownOversizedPage("page:a"))

	middleware.rememberOversizedPage(t.Context(), "page:a")
	assert.True(t, middleware.isKnownOversizedPage("page:a"))

	require.NoError(t, middleware.oversizedPages.Put("page:a", time.Now().Add(-time.Second)))
	assert.False(t, middleware.isKnownOversizedPage("page:a"), "an expired entry lets the cache try the page again")
	_, stillStored := middleware.oversizedPages.Get("page:a")
	assert.False(t, stillStored, "an expired entry is dropped")
}

func TestCacheMiddleware_OversizedPageKeepsTheHeadersItHadWritten(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("<p>not found</p>", oversizedTestLimit)
	var renders atomic.Int64
	router := newOversizedTestRouter(t, &renders, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Page-Header", "kept")
		w.Header().Set(headerContentLength, "12345")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(body[:oversizedTestLimit+1]))
		w.Header().Set("X-Late-Header", "dropped")
		_, _ = w.Write([]byte(body[oversizedTestLimit+1:]))
	})

	recorder := serveStaticTestRequest(t, router, nil)

	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Equal(t, body, recorder.Body.String())
	assert.Equal(t, "kept", recorder.Header().Get("X-Page-Header"))
	assert.Empty(t, recorder.Header().Get("X-Late-Header"), "headers set after the body passed the limit were never sent")
	assert.Empty(t, recorder.Header().Get(headerContentLength))
	assert.Equal(t, int64(1), renders.Load())
}

func TestCacheMiddleware_OversizedHeadRequestSendsHeadersOnly(t *testing.T) {
	t.Parallel()

	var renders atomic.Int64
	router := newOversizedTestRouter(t, &renders, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Page-Header", "kept")
		for range 8 {
			if _, err := w.Write([]byte(strings.Repeat("c", oversizedTestLimit))); err != nil {
				return
			}
		}
	})

	recorder := serveStaticTestRequest(t, router, func(request *http.Request) { request.Method = http.MethodHead })

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Empty(t, recorder.Body.String())
	assert.Equal(t, "kept", recorder.Header().Get("X-Page-Header"))
	assert.Equal(t, int64(1), renders.Load())
}

func TestCacheMiddleware_SharedRenderOfAnOversizedPageRendersItsOwnCopy(t *testing.T) {
	t.Parallel()

	middleware := &CacheMiddleware{config: CacheMiddlewareConfig{MaxCacheablePageBytes: oversizedTestLimit}}
	var renders atomic.Int64
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		renders.Add(1)
		_, _ = w.Write([]byte("own copy"))
	})
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, staticTestRoute, nil)
	recorder := httptest.NewRecorder()

	middleware.serveOversizedPage(request.Context(), recorder, request, next, &oversizedPageError{page: nil}, false)

	assert.Equal(t, "own copy", recorder.Body.String())
	assert.Equal(t, int64(1), renders.Load())
}

func TestCacheMiddleware_WarnsAboutAnOversizedRouteOnce(t *testing.T) {
	t.Parallel()

	middleware := &CacheMiddleware{}
	for _, pattern := range []string{"/pricing", "/pricing", "/docs"} {
		routeContext := chi.NewRouteContext()
		routeContext.RoutePatterns = []string{pattern}
		ctx := context.WithValue(t.Context(), chi.RouteCtxKey, routeContext)
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, pattern, nil)
		middleware.warnOversizedPageOnce(ctx, request)
	}

	warnedRoutes := 0
	middleware.oversizedPageWarnings.Range(func(any, any) bool {
		warnedRoutes++
		return true
	})
	assert.Equal(t, 2, warnedRoutes)
}

func TestOversizedPageError_MatchesTheSentinel(t *testing.T) {
	t.Parallel()

	err := error(&oversizedPageError{page: nil})

	require.ErrorIs(t, err, errCacheablePageTooLarge)
	assert.Equal(t, errCacheablePageTooLarge.Error(), err.Error())
}

func TestBoundedPageReader(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		input        string
		limit        int64
		wantContent  string
		wantExceeded bool
	}{
		{name: "under the limit", input: "hell", limit: 5, wantContent: "hell", wantExceeded: false},
		{name: "exactly at the limit", input: "hello", limit: 5, wantContent: "hello", wantExceeded: false},
		{name: "over the limit", input: "hello world", limit: 5, wantContent: "hello ", wantExceeded: true},
		{name: "largest limit", input: "hello", limit: math.MaxInt64, wantContent: "hello", wantExceeded: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			reader := &boundedPageReader{reader: strings.NewReader(testCase.input), remaining: testCase.limit}
			content, err := io.ReadAll(reader)

			require.NoError(t, err)
			assert.Equal(t, testCase.wantContent, string(content))
			assert.Equal(t, testCase.wantExceeded, reader.exceeded)
		})
	}
}

func TestPipeResponseWriter_RecordsTheResponseAtTheWriteThatPassesTheLimit(t *testing.T) {
	t.Parallel()

	overflow := &pageOverflow{limit: 4}
	writer := &pipeResponseWriter{Writer: io.Discard, header: make(http.Header), overflow: overflow, statusCode: http.StatusOK}

	writer.Header().Set("X-Early", "yes")
	writer.WriteHeader(http.StatusAccepted)
	_, _ = writer.Write([]byte("abc"))
	assert.Nil(t, overflow.header, "nothing is recorded within the limit")

	_, _ = writer.Write([]byte("de"))
	writer.Header().Set("X-Late", "yes")
	_, _ = writer.Write([]byte("f"))

	require.NotNil(t, overflow.header)
	assert.Equal(t, "yes", overflow.header.Get("X-Early"))
	assert.Empty(t, overflow.header.Get("X-Late"))
	assert.Equal(t, http.StatusAccepted, overflow.statusCode)
}

func TestPipeResponseWriter_RecordsAnEmptyHeaderSet(t *testing.T) {
	t.Parallel()

	overflow := &pageOverflow{limit: 0}
	writer := &pipeResponseWriter{Writer: io.Discard, header: nil, overflow: overflow, statusCode: http.StatusOK}

	_, _ = writer.Write([]byte("a"))

	assert.NotNil(t, overflow.header)
	assert.Equal(t, http.StatusOK, overflow.statusCode)
}

func awaitSignal(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(10 * time.Second):
		t.Fatal(message)
	}
}

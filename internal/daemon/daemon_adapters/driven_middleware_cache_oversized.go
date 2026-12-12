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
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultMaxRememberedOversizedPages is how many oversized pages the cache middleware
	// remembers when MaxRememberedOversizedPages is not set.
	defaultMaxRememberedOversizedPages = 4096

	// oversizedPageRetryInterval is how long a page that passed the cacheable size limit is
	// streamed without buffering before the cache tries it again.
	oversizedPageRetryInterval = 10 * time.Minute
)

// pageOverflow records the response a page had committed when its body passed the
// cacheable size limit. The handler's goroutine fills it before the bytes that pass the
// limit enter the pipe, so the reader that sees those bytes also sees the record.
type pageOverflow struct {
	// header is a copy of the page's headers at the write that passed the limit, and is nil
	// until then.
	header http.Header

	// limit is the cacheable size limit in bytes.
	limit int64

	// statusCode is the status the page had written when it passed the limit.
	statusCode int
}

// boundedPageReader reads an upstream page stream and stops once more than remaining
// bytes have been read, bounding the raw HTML the cache middleware buffers.
//
// It ends the stream with io.EOF rather than an error, so a compressor reading through it
// finishes cleanly; exceeded then tells the caller that the stream was cut short.
type boundedPageReader struct {
	// reader is the upstream page stream.
	reader io.Reader

	// remaining is the number of bytes still allowed.
	remaining int64

	// exceeded is set once the stream has passed the limit.
	exceeded bool
}

// oversizedPage is a page render that passed the cacheable size limit part way through.
// It holds what has been read so far and the rest of the stream, so the same render can
// be sent on to the client uncached.
type oversizedPage struct {
	// captured holds the raw bytes read before the limit was passed.
	captured *bytes.Buffer

	// reader is the rest of the page stream.
	reader *io.PipeReader

	// upstreamStatus receives the handler's final response once it returns; receiving from
	// it joins the handler's goroutine.
	upstreamStatus <-chan upstreamResponse

	// overflow holds the status and headers the page had committed.
	overflow *pageOverflow
}

// oversizedPageError reports that a page render passed the cacheable size limit. It
// carries the render so the request that started it can stream it on; requests that
// shared the render through singleflight must not touch the page.
type oversizedPageError struct {
	// page is the render in progress.
	page *oversizedPage

	// artefactID identifies the cache entry the page would have been stored under.
	artefactID string
}

// flushingWriter writes to an HTTP response and flushes after every write, so a page
// streamed on uncached reaches the client as it is rendered.
type flushingWriter struct {
	// writer receives the bytes.
	writer io.Writer

	// controller flushes the response.
	controller *http.ResponseController
}

// newOversizedPageError hands a render that passed the cacheable size limit to the
// request that started it.
//
// Takes captured (*bytes.Buffer) which holds the bytes read so far; ownership passes to
// the returned page.
// Takes reader (*io.PipeReader) which is the rest of the render.
// Takes upstreamStatus (<-chan upstreamResponse) which joins the handler's goroutine.
// Takes overflow (*pageOverflow) which holds the committed status and headers.
// Takes artefactID (string) which identifies the cache entry of the page.
//
// Returns *oversizedPageError which carries the render.
func newOversizedPageError(
	captured *bytes.Buffer,
	reader *io.PipeReader,
	upstreamStatus <-chan upstreamResponse,
	overflow *pageOverflow,
	artefactID string,
) *oversizedPageError {
	return &oversizedPageError{
		page: &oversizedPage{
			captured:       captured,
			reader:         reader,
			upstreamStatus: upstreamStatus,
			overflow:       overflow,
		},
		artefactID: artefactID,
	}
}

// Read reads from the upstream stream until the limit is passed.
//
// Takes p ([]byte) which receives the bytes read.
//
// Returns int which is the number of bytes read.
// Returns error which is io.EOF once the limit has been passed, or the upstream error.
func (b *boundedPageReader) Read(p []byte) (int, error) {
	if b.exceeded {
		return 0, io.EOF
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining+1]
	}
	n, err := b.reader.Read(p)
	b.remaining -= int64(n)
	if b.remaining < 0 {
		b.exceeded = true
		return n, io.EOF
	}
	return n, err
}

// Error describes the error.
//
// Returns string which is the message of errCacheablePageTooLarge.
func (*oversizedPageError) Error() string {
	return errCacheablePageTooLarge.Error()
}

// Unwrap returns errCacheablePageTooLarge, so errors.Is matches the sentinel.
//
// Returns error which is errCacheablePageTooLarge.
func (*oversizedPageError) Unwrap() error {
	return errCacheablePageTooLarge
}

// streamTo sends an oversized page with its committed status and headers.
//
// The captured bytes precede the streamed body. When the page has no encoding of its own,
// the body uses a supported encoding accepted by the client. A HEAD request sends only
// status and headers and stops the render.
//
// The capture buffer is released after use. The function waits for the handler to finish
// before returning.
//
// Takes w (http.ResponseWriter) which receives the response.
// Takes r (*http.Request) which is the request being answered.
//
// Returns error which reports a failed write or read.
func (page *oversizedPage) streamTo(w http.ResponseWriter, r *http.Request) error {
	defer func() { <-page.upstreamStatus }()

	copyPageHeaders(w.Header(), page.overflow.header)
	if r.Method == http.MethodHead {
		w.WriteHeader(page.overflow.statusCode)
		page.releaseCaptured()
		return page.reader.Close()
	}

	body := w
	if page.overflow.header.Get(headerContentEncoding) == "" {
		compressor, isBrotli := newStreamingCompressor(r.Context(), w, r.Header.Get(headerAcceptEncoding))
		if compressor != nil {
			defer releaseCompressor(compressor, isBrotli)
			mergeVary(w.Header(), headerValVaryAcceptEncoding)
			compressedWriter := getCompressedResponseWriter(w, compressor)
			defer releaseCompressedResponseWriter(compressedWriter)
			body = compressedWriter
		}
	}
	body.WriteHeader(page.overflow.statusCode)

	_, err := body.Write(page.captured.Bytes())
	page.releaseCaptured()
	if err == nil {
		_, err = io.Copy(&flushingWriter{writer: body, controller: http.NewResponseController(body)}, page.reader)
	}
	_ = page.reader.CloseWithError(err)
	return err
}

// releaseCaptured returns the capture buffer to its pool.
func (page *oversizedPage) releaseCaptured() {
	releaseHTMLBuffer(page.captured)
	page.captured = nil
}

// Write writes p to the response and flushes it. A response that cannot flush is written
// without flushing.
//
// Takes p ([]byte) which holds the bytes to write.
//
// Returns int which is the number of bytes written.
// Returns error when the write or the flush fails.
func (f *flushingWriter) Write(p []byte) (int, error) {
	n, err := f.writer.Write(p)
	if err != nil {
		return n, err
	}
	if flushErr := f.controller.Flush(); flushErr != nil && !errors.Is(flushErr, http.ErrNotSupported) {
		return n, flushErr
	}
	return n, nil
}

// serveOversizedPage serves a page that exceeds the cacheable size limit.
//
// The request that started the render streams the result to its client. Other requests
// waiting for that render each invoke the handler directly. Both paths skip the cache.
//
// Takes w (http.ResponseWriter) which receives the response.
// Takes r (*http.Request) which is the request being answered.
// Takes next (http.Handler) which renders the page for a request that shared the render.
// Takes oversized (*oversizedPageError) which carries the render in progress.
// Takes rendered (bool) which is true for the request that started the render. That
// request also remembers the page, so later requests for it skip the buffering.
func (m *CacheMiddleware) serveOversizedPage(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	next http.Handler,
	oversized *oversizedPageError,
	rendered bool,
) {
	m.warnOversizedPageOnce(ctx, r)
	if !rendered {
		next.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	m.rememberOversizedPage(ctx, oversized.artefactID)
	if err := oversized.page.streamTo(w, r.WithContext(ctx)); err != nil {
		ctx, l := logger_domain.From(ctx, log)
		l.Debug(ctx, "Streaming an oversized page to the client stopped early", logger_domain.Error(err))
	}
}

// isKnownOversizedPage reports whether the page cached under artefactID passed the
// cacheable size limit recently, so it can be streamed without buffering it first.
//
// An entry older than oversizedPageRetryInterval is dropped, so a page that has become
// smaller is cached again.
//
// Takes artefactID (string) which identifies the cache entry.
//
// Returns bool which is true when the page should skip the cache.
func (m *CacheMiddleware) isKnownOversizedPage(artefactID string) bool {
	retryAt, found := m.oversizedPages.Get(artefactID)
	if !found {
		return false
	}
	if time.Now().Before(retryAt) {
		return true
	}
	m.oversizedPages.Remove(artefactID)
	return false
}

// rememberOversizedPage records that the page cached under artefactID passed the
// cacheable size limit, so requests in the next oversizedPageRetryInterval skip the
// buffering.
//
// Takes artefactID (string) which identifies the cache entry.
func (m *CacheMiddleware) rememberOversizedPage(ctx context.Context, artefactID string) {
	if err := m.oversizedPages.Put(artefactID, time.Now().Add(oversizedPageRetryInterval)); err != nil {
		ctx, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Could not remember an oversized page", logger_domain.Error(err))
	}
}

// warnOversizedPageOnce logs, once per route, that a page passed the cacheable size limit
// and is being served uncached.
//
// Takes r (*http.Request) which is the request whose page passed the limit.
func (m *CacheMiddleware) warnOversizedPageOnce(ctx context.Context, r *http.Request) {
	route := matchedRoutePattern(chi.RouteContext(ctx))
	if _, alreadyWarned := m.oversizedPageWarnings.LoadOrStore(route, struct{}{}); alreadyWarned {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "Rendered page exceeds the cacheable size limit; streaming it uncached. "+
		"Raise MaxCacheablePageBytes (PIKO_MAX_CACHEABLE_PAGE_BYTES) to cache it",
		logger_domain.String("route", route),
		logger_domain.String("path", r.URL.Path),
		logger_domain.Int64("limit_bytes", m.maxCacheablePageBytes()))
}

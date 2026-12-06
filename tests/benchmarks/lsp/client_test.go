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

package lspbench_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	maxMessageBytes        = 64 << 20
	maxHeaderLineBytes     = 4096
	maxHeaderLines         = 32
	maxEventsPerDocument   = 50000
	defaultWriteTimeout    = 30 * time.Second
	maxQueuedReplies       = 1024
	methodPublishDiagnosis = "textDocument/publishDiagnostics"
	methodAnalysisComplete = "piko/analysisComplete"
	diagnosticSeverityErr  = 1
)

var (
	errMessageTooLarge      = errors.New("lsp message exceeds the size bound")
	errMissingContentLength = errors.New("lsp message has no Content-Length header")
	errTooManyHeaders       = errors.New("lsp message has too many header lines")
	errHeaderTooLong        = errors.New("lsp header line exceeds the size bound")
	errClientClosed         = errors.New("lsp client closed")
	errReplyQueueFull       = errors.New("lsp reply queue is full")
)

type wireMessage struct {
	Error   *wireError      `json:"error,omitempty"`
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
}

type wireError struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

func (e *wireError) Error() string {
	return fmt.Sprintf("lsp error %d: %s", e.Code, e.Message)
}

func readFrame(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for range maxHeaderLines {
		line, err := readHeaderLine(reader)
		if err != nil {
			return nil, err
		}
		if line == "" {
			if contentLength < 0 {
				return nil, errMissingContentLength
			}
			body := make([]byte, contentLength)
			if _, err := io.ReadFull(reader, body); err != nil {
				return nil, fmt.Errorf("reading lsp body: %w", err)
			}
			return body, nil
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			return nil, fmt.Errorf("malformed lsp header %q", line)
		}
		if !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			continue
		}
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid Content-Length %q", value)
		}
		if parsed > maxMessageBytes {
			return nil, fmt.Errorf("%w: %d bytes", errMessageTooLarge, parsed)
		}
		contentLength = parsed
	}
	return nil, errTooManyHeaders
}

func readHeaderLine(reader *bufio.Reader) (string, error) {
	var line []byte
	for {
		fragment, isPrefix, err := reader.ReadLine()
		if err != nil {
			return "", err
		}
		line = append(line, fragment...)
		if len(line) > maxHeaderLineBytes {
			return "", errHeaderTooLong
		}
		if !isPrefix {
			return string(line), nil
		}
	}
}

func encodeFrame(body []byte) []byte {
	header := "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n"
	frame := make([]byte, 0, len(header)+len(body))
	frame = append(frame, header...)
	return append(frame, body...)
}

type eventKind int

const (
	eventPublish eventKind = iota + 1
	eventAnalysisComplete
)

type documentEvent struct {
	at          time.Time
	kind        eventKind
	version     int32
	diagnostics int
	errors      int
	versioned   bool
}

type eventLog struct {
	progress      chan struct{}
	byPath        map[string][]documentEvent
	latestErrors  map[string][]wireRange
	methodCounts  map[string]int
	mu            sync.Mutex
	dropped       int
	parseFailures int
}

func newEventLog() *eventLog {
	return &eventLog{
		progress:     make(chan struct{}),
		byPath:       make(map[string][]documentEvent),
		latestErrors: make(map[string][]wireRange),
		methodCounts: make(map[string]int),
	}
}

type publishParams struct {
	Version     *int32 `json:"version,omitempty"`
	URI         string `json:"uri"`
	Diagnostics []struct {
		Message  string    `json:"message"`
		Range    wireRange `json:"range"`
		Severity int       `json:"severity"`
	} `json:"diagnostics"`
}

type wirePosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type wireRange struct {
	Start wirePosition `json:"start"`
	End   wirePosition `json:"end"`
}

func (r wireRange) contains(line, character int) bool {
	if line < r.Start.Line || line > r.End.Line {
		return false
	}
	if line == r.Start.Line && character < r.Start.Character {
		return false
	}
	return line != r.End.Line || character < r.End.Character
}

type analysisCompleteParams struct {
	URI     string `json:"uri"`
	Version int32  `json:"version"`
}

func (l *eventLog) recordNotification(method string, params json.RawMessage, at time.Time) {
	var path string
	var errorRanges []wireRange
	event := documentEvent{at: at}
	switch method {
	case methodPublishDiagnosis:
		var decoded publishParams
		if err := json.Unmarshal(params, &decoded); err != nil {
			l.countParseFailure(method)
			return
		}
		path = pathFromURI(decoded.URI)
		event.kind = eventPublish
		event.diagnostics = len(decoded.Diagnostics)
		if decoded.Version != nil {
			event.version = *decoded.Version
			event.versioned = true
		}
		errorRanges = []wireRange{}
		for _, diagnostic := range decoded.Diagnostics {
			if diagnostic.Severity == diagnosticSeverityErr {
				event.errors++
				errorRanges = append(errorRanges, diagnostic.Range)
			}
		}
	case methodAnalysisComplete:
		var decoded analysisCompleteParams
		if err := json.Unmarshal(params, &decoded); err != nil {
			l.countParseFailure(method)
			return
		}
		path = pathFromURI(decoded.URI)
		event.kind = eventAnalysisComplete
		event.version = decoded.Version
	}

	l.mu.Lock()
	l.methodCounts[method]++
	if path != "" && errorRanges != nil {
		l.latestErrors[path] = errorRanges
	}
	if path != "" {
		if len(l.byPath[path]) >= maxEventsPerDocument {
			l.dropped++
		} else {
			l.byPath[path] = append(l.byPath[path], event)
		}
	}
	previous := l.progress
	l.progress = make(chan struct{})
	l.mu.Unlock()
	close(previous)
}

func (l *eventLog) countParseFailure(method string) {
	l.mu.Lock()
	l.parseFailures++
	l.methodCounts[method]++
	l.mu.Unlock()
}

func (l *eventLog) waitFor(ctx context.Context, predicate func() bool) error {
	for {
		l.mu.Lock()
		satisfied := predicate()
		progress := l.progress
		l.mu.Unlock()
		if satisfied {
			return nil
		}
		select {
		case <-progress:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

func (l *eventLog) completionAfterLocked(path string, minimumVersion int32, after time.Time) (documentEvent, bool) {
	for _, event := range l.byPath[path] {
		if event.kind == eventAnalysisComplete && event.version >= minimumVersion && !event.at.Before(after) {
			return event, true
		}
	}
	return documentEvent{}, false
}

func (l *eventLog) lastPublishBetweenLocked(path string, from, until time.Time) (documentEvent, bool) {
	var found documentEvent
	ok := false
	for _, event := range l.byPath[path] {
		if event.kind != eventPublish || event.at.Before(from) || event.at.After(until) {
			continue
		}
		found = event
		ok = true
	}
	return found, ok
}

func (l *eventLog) firstPublishAfterLocked(path string, after time.Time) (documentEvent, bool) {
	for _, event := range l.byPath[path] {
		if event.kind == eventPublish && !event.at.Before(after) {
			return event, true
		}
	}
	return documentEvent{}, false
}

func (l *eventLog) satisfied(path string, minimumVersion int32, after time.Time) bool {
	_, ok := l.completionAfterLocked(path, minimumVersion, after)
	return ok
}

type editTiming struct {
	toDiagnostics time.Duration
	toAnalysis    time.Duration
	errors        int
	found         bool
}

func (l *eventLog) timingFor(path string, minimumVersion int32, sentAt time.Time) editTiming {
	l.mu.Lock()
	defer l.mu.Unlock()
	completion, ok := l.completionAfterLocked(path, minimumVersion, sentAt)
	if !ok {
		return editTiming{}
	}
	timing := editTiming{toAnalysis: completion.at.Sub(sentAt), toDiagnostics: completion.at.Sub(sentAt), found: true}
	if publish, published := l.lastPublishBetweenLocked(path, sentAt, completion.at); published {
		timing.toDiagnostics = publish.at.Sub(sentAt)
		timing.errors = publish.errors
	}
	return timing
}

func (l *eventLog) firstPublishLatency(path string, sentAt time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	publish, ok := l.firstPublishAfterLocked(path, sentAt)
	if !ok {
		return 0, false
	}
	return publish.at.Sub(sentAt), true
}

func (l *eventLog) firstVersionedPublish(path string, minimumVersion int32, sentAt time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, event := range l.byPath[path] {
		if event.kind == eventPublish && event.versioned && event.version >= minimumVersion && !event.at.Before(sentAt) {
			return event.at.Sub(sentAt), true
		}
	}
	return 0, false
}

func (l *eventLog) publishVersionRegressions(path string, after time.Time) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	regressions := 0
	versioned := false
	var highest int32
	for _, event := range l.byPath[path] {
		if event.kind != eventPublish || !event.versioned || event.at.Before(after) {
			continue
		}
		versioned = true
		if event.version < highest {
			regressions++
		}
		highest = max(highest, event.version)
	}
	return regressions, versioned
}

func (l *eventLog) underError(path string, line, character int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, errorRange := range l.latestErrors[path] {
		if errorRange.contains(line, character) {
			return true
		}
	}
	return false
}

func (l *eventLog) completionsBetween(path string, from, until time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := 0
	for _, event := range l.byPath[path] {
		if event.kind == eventAnalysisComplete && !event.at.Before(from) && !event.at.After(until) {
			count++
		}
	}
	return count
}

func (l *eventLog) counters() (map[string]int, int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	counts := make(map[string]int, len(l.methodCounts))
	maps.Copy(counts, l.methodCounts)
	return counts, l.dropped, l.parseFailures
}

func fileURI(path string) string {
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func pathFromURI(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "file" {
		return raw
	}
	return parsed.Path
}

type lspClient struct {
	writer         *os.File
	events         *eventLog
	pending        map[int64]chan wireMessage
	replies        chan wireMessage
	readerDone     chan struct{}
	replierDone    chan struct{}
	readErr        error
	lastReplyErr   error
	nextID         atomic.Int64
	serverRequests atomic.Int64
	failedReplies  int
	writeMu        sync.Mutex
	pendingMu      sync.Mutex
	replyMu        sync.Mutex
}

func newLSPClient(reader io.Reader, writer *os.File, events *eventLog) *lspClient {
	client := &lspClient{
		writer:      writer,
		events:      events,
		pending:     make(map[int64]chan wireMessage),
		replies:     make(chan wireMessage, maxQueuedReplies),
		readerDone:  make(chan struct{}),
		replierDone: make(chan struct{}),
	}
	go client.readLoop(bufio.NewReaderSize(reader, 64<<10))
	go client.replyLoop()
	return client
}

func (c *lspClient) readLoop(reader *bufio.Reader) {
	defer close(c.readerDone)
	for {
		body, err := readFrame(reader)
		if err != nil {
			c.readErr = err
			return
		}
		receivedAt := time.Now()
		var message wireMessage
		if err := json.Unmarshal(body, &message); err != nil {
			c.events.countParseFailure("<malformed>")
			continue
		}
		switch {
		case message.Method != "" && len(message.ID) > 0:
			c.answerServerRequest(message)
		case message.Method != "":
			c.events.recordNotification(message.Method, message.Params, receivedAt)
		case len(message.ID) > 0:
			c.deliverResponse(message)
		}
	}
}

func (c *lspClient) answerServerRequest(message wireMessage) {
	c.serverRequests.Add(1)
	var result any
	if message.Method == "workspace/configuration" {
		var params struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(message.Params, &params); err == nil {
			result = make([]any, len(params.Items))
		}
	}
	encodedResult, err := json.Marshal(result)
	if err != nil {
		return
	}
	select {
	case c.replies <- wireMessage{JSONRPC: "2.0", ID: message.ID, Result: encodedResult}:
	default:
		c.recordReplyFailure(fmt.Errorf("answering %s: %w", message.Method, errReplyQueueFull))
	}
}

func (c *lspClient) replyLoop() {
	defer close(c.replierDone)
	for {
		select {
		case reply := <-c.replies:
			if err := c.writeMessage(context.Background(), reply); err != nil {
				c.recordReplyFailure(fmt.Errorf("replying to server request %s: %w", reply.ID, err))
			}
		case <-c.readerDone:
			return
		}
	}
}

func (c *lspClient) recordReplyFailure(err error) {
	c.replyMu.Lock()
	defer c.replyMu.Unlock()
	c.failedReplies++
	c.lastReplyErr = err
}

func (c *lspClient) replyFailures() (int, error) {
	c.replyMu.Lock()
	defer c.replyMu.Unlock()
	return c.failedReplies, c.lastReplyErr
}

func (c *lspClient) deliverResponse(message wireMessage) {
	identifier, err := strconv.ParseInt(string(message.ID), 10, 64)
	if err != nil {
		return
	}
	c.pendingMu.Lock()
	waiter, ok := c.pending[identifier]
	delete(c.pending, identifier)
	c.pendingMu.Unlock()
	if ok {
		waiter <- message
	}
}

func (c *lspClient) writeMessage(ctx context.Context, message wireMessage) error {
	body, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encoding lsp message: %w", err)
	}
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(defaultWriteTimeout)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.writer.SetWriteDeadline(deadline); err != nil {
		return fmt.Errorf("setting lsp write deadline: %w", err)
	}
	if _, err := c.writer.Write(encodeFrame(body)); err != nil {
		return fmt.Errorf("writing lsp message %s: %w", message.Method, err)
	}
	return nil
}

func (c *lspClient) Notify(ctx context.Context, method string, params any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("encoding %s params: %w", method, err)
	}
	return c.writeMessage(ctx, wireMessage{JSONRPC: "2.0", Method: method, Params: encoded})
}

func (c *lspClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encoding %s params: %w", method, err)
	}
	identifier := c.nextID.Add(1)
	waiter := make(chan wireMessage, 1)
	c.pendingMu.Lock()
	c.pending[identifier] = waiter
	c.pendingMu.Unlock()

	request := wireMessage{JSONRPC: "2.0", ID: json.RawMessage(strconv.FormatInt(identifier, 10)), Method: method, Params: encoded}
	if err := c.writeMessage(ctx, request); err != nil {
		c.forget(identifier)
		return nil, err
	}

	select {
	case response := <-waiter:
		if response.Error != nil {
			return nil, fmt.Errorf("%s: %w", method, response.Error)
		}
		return response.Result, nil
	case <-ctx.Done():
		c.forget(identifier)
		cancelContext, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), time.Second, errors.New("sending $/cancelRequest timed out"))
		defer cancel()
		_ = c.Notify(cancelContext, "$/cancelRequest", map[string]int64{"id": identifier})
		return nil, fmt.Errorf("%s: %w", method, context.Cause(ctx))
	case <-c.readerDone:
		return nil, fmt.Errorf("%s: %w (%w)", method, errClientClosed, c.readErr)
	}
}

func (c *lspClient) forget(identifier int64) {
	c.pendingMu.Lock()
	delete(c.pending, identifier)
	c.pendingMu.Unlock()
}

func TestReadFrame(t *testing.T) {
	testCases := []struct {
		name    string
		input   string
		want    string
		wantErr error
	}{
		{name: "single frame", input: "Content-Length: 2\r\n\r\n{}", want: "{}"},
		{name: "extra header", input: "Content-Type: x\r\nContent-Length: 4\r\n\r\nnull", want: "null"},
		{name: "missing length", input: "Content-Type: x\r\n\r\n{}", wantErr: errMissingContentLength},
		{name: "oversized", input: "Content-Length: 999999999\r\n\r\n", wantErr: errMessageTooLarge},
		{name: "header too long", input: strings.Repeat("a", maxHeaderLineBytes+10) + "\r\n", wantErr: errHeaderTooLong},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			body, err := readFrame(bufio.NewReaderSize(strings.NewReader(testCase.input), 16))
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, string(body))
		})
	}
}

func TestEncodeFrameRoundTrip(t *testing.T) {
	frame := encodeFrame([]byte(`{"jsonrpc":"2.0"}`))
	body, err := readFrame(bufio.NewReader(bytes.NewReader(frame)))
	require.NoError(t, err)
	assert.JSONEq(t, `{"jsonrpc":"2.0"}`, string(body))
}

func TestEventLogTiming(t *testing.T) {
	events := newEventLog()
	sentAt := time.Now()
	publish, err := json.Marshal(map[string]any{"uri": fileURI("/tmp/page.pk"), "diagnostics": []map[string]any{{"severity": 1, "message": "x"}}})
	require.NoError(t, err)
	complete, err := json.Marshal(map[string]any{"uri": fileURI("/tmp/page.pk"), "version": 3})
	require.NoError(t, err)
	events.recordNotification(methodPublishDiagnosis, publish, sentAt.Add(10*time.Millisecond))
	events.recordNotification(methodAnalysisComplete, complete, sentAt.Add(12*time.Millisecond))

	timing := events.timingFor("/tmp/page.pk", 2, sentAt)
	require.True(t, timing.found)
	assert.Equal(t, 10*time.Millisecond, timing.toDiagnostics)
	assert.Equal(t, 12*time.Millisecond, timing.toAnalysis)
	assert.Equal(t, 1, timing.errors)
	assert.False(t, events.timingFor("/tmp/page.pk", 4, sentAt).found)

	ctx, cancel := context.WithTimeoutCause(t.Context(), 20*time.Millisecond, errors.New("expected timeout"))
	defer cancel()
	err = events.waitFor(ctx, func() bool { return events.satisfied("/tmp/page.pk", 4, sentAt) })
	require.EqualError(t, err, "expected timeout")
}

func TestEventLogTracksTheLatestErrorRanges(t *testing.T) {
	events := newEventLog()
	publish := func(diagnostics []map[string]any) {
		encoded, err := json.Marshal(map[string]any{"uri": fileURI("/tmp/page.pk"), "diagnostics": diagnostics})
		require.NoError(t, err)
		events.recordNotification(methodPublishDiagnosis, encoded, time.Now())
	}
	errorAt := map[string]any{"severity": 1, "message": "x", "range": map[string]any{
		"start": map[string]any{"line": 3, "character": 9}, "end": map[string]any{"line": 3, "character": 27},
	}}
	publish([]map[string]any{errorAt})
	assert.True(t, events.underError("/tmp/page.pk", 3, 22))
	assert.False(t, events.underError("/tmp/page.pk", 3, 27))
	assert.False(t, events.underError("/tmp/page.pk", 2, 22))
	publish([]map[string]any{})
	assert.False(t, events.underError("/tmp/page.pk", 3, 22), "a later publish without errors clears them")
}

func TestLSPClientAnswersServerRequestsFromTheWriterGoroutine(t *testing.T) {
	serverToClientRead, serverToClientWrite, err := os.Pipe()
	require.NoError(t, err)
	clientToServerRead, clientToServerWrite, err := os.Pipe()
	require.NoError(t, err)
	client := newLSPClient(serverToClientRead, clientToServerWrite, newEventLog())
	t.Cleanup(func() {
		_ = serverToClientWrite.Close()
		<-client.readerDone
		<-client.replierDone
		_ = serverToClientRead.Close()
		_ = clientToServerWrite.Close()
		_ = clientToServerRead.Close()
	})

	request := []byte(`{"jsonrpc":"2.0","id":7,"method":"workspace/configuration","params":{"items":[{},{}]}}`)
	_, err = serverToClientWrite.Write(encodeFrame(request))
	require.NoError(t, err)

	reply, err := readFrame(bufio.NewReader(clientToServerRead))
	require.NoError(t, err)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":7,"result":[null,null]}`, string(reply))
	failures, _ := client.replyFailures()
	assert.Zero(t, failures)
}

func TestLSPClientRecordsAFailedReply(t *testing.T) {
	serverToClientRead, serverToClientWrite, err := os.Pipe()
	require.NoError(t, err)
	clientToServerRead, clientToServerWrite, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, clientToServerRead.Close())
	client := newLSPClient(serverToClientRead, clientToServerWrite, newEventLog())
	t.Cleanup(func() {
		_ = serverToClientWrite.Close()
		<-client.readerDone
		<-client.replierDone
		_ = serverToClientRead.Close()
		_ = clientToServerWrite.Close()
	})

	_, err = serverToClientWrite.Write(encodeFrame([]byte(`{"jsonrpc":"2.0","id":3,"method":"client/registerCapability","params":{}}`)))
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		failures, _ := client.replyFailures()
		return failures == 1
	}, 5*time.Second, 5*time.Millisecond)
	_, lastErr := client.replyFailures()
	require.ErrorContains(t, lastErr, "replying to server request 3")
}

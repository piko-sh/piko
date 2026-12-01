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

package lsp_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func validTCPDependencies(t *testing.T) TCPAdapterDependencies {
	t.Helper()
	return TCPAdapterDependencies{
		Addr:                 "localhost:0",
		CoordinatorService:   &stdioStubCoordinatorService{},
		Resolver:             &stdioStubResolverPort{},
		TypeInspectorManager: inspector_domain.NewTypeBuilder(inspector_dto.Config{}),
		DocCache:             lsp_domain.NewDocumentCache(),
		LSPReader:            &stdioStubFSReader{},
		PathsConfig:          &config.PathsConfig{},
		FormattingEnabled:    false,
	}
}

func TestNewTCPAdapter(t *testing.T) {
	t.Parallel()

	t.Run("returns adapter when all dependencies are non-nil", func(t *testing.T) {
		t.Parallel()

		adapter, err := NewTCPAdapter(validTCPDependencies(t))

		require.NoError(t, err)
		require.NotNil(t, adapter)
	})

	t.Run("returns error when CoordinatorService is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.CoordinatorService = nil

		adapter, err := NewTCPAdapter(dependencies)

		require.Error(t, err)
		assert.Nil(t, adapter)
		assert.Contains(t, err.Error(), "coordinatorService cannot be nil")
	})

	t.Run("returns error when Resolver is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.Resolver = nil

		adapter, err := NewTCPAdapter(dependencies)

		require.Error(t, err)
		assert.Nil(t, adapter)
		assert.Contains(t, err.Error(), "resolver cannot be nil")
	})

	t.Run("returns error when TypeInspectorManager is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.TypeInspectorManager = nil

		adapter, err := NewTCPAdapter(dependencies)

		require.Error(t, err)
		assert.Nil(t, adapter)
		assert.Contains(t, err.Error(), "typeInspectorManager cannot be nil")
	})

	t.Run("returns error when DocCache is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.DocCache = nil

		adapter, err := NewTCPAdapter(dependencies)

		require.Error(t, err)
		assert.Nil(t, adapter)
		assert.Contains(t, err.Error(), "docCache cannot be nil")
	})

	t.Run("returns error when LSPReader is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.LSPReader = nil

		adapter, err := NewTCPAdapter(dependencies)

		require.Error(t, err)
		assert.Nil(t, adapter)
		assert.Contains(t, err.Error(), "lspReader cannot be nil")
	})

	t.Run("returns error when PathsConfig is nil", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.PathsConfig = nil

		adapter, err := NewTCPAdapter(dependencies)

		require.Error(t, err)
		assert.Nil(t, adapter)
		assert.Contains(t, err.Error(), "pathsConfig cannot be nil")
	})

	t.Run("applies high defaults for optional knobs", func(t *testing.T) {
		t.Parallel()

		adapter, err := NewTCPAdapter(validTCPDependencies(t))
		require.NoError(t, err)
		concrete, ok := adapter.(*tcpAdapter)
		require.True(t, ok)
		assert.Equal(t, int64(defaultMaxLSPMessageBytes), concrete.maxMessageBytes)
		assert.Equal(t, defaultLSPConnectionInactivityTimeout, concrete.connectionInactivityTimeout)
		assert.Equal(t, DefaultMaxConcurrentLSPConnections, cap(concrete.connectionSemaphore))
	})

	t.Run("respects explicit knob overrides", func(t *testing.T) {
		t.Parallel()

		dependencies := validTCPDependencies(t)
		dependencies.MaxMessageBytes = 4096
		dependencies.MaxConcurrentConnections = 8
		dependencies.ConnectionInactivityTimeout = time.Minute

		adapter, err := NewTCPAdapter(dependencies)
		require.NoError(t, err)
		concrete, ok := adapter.(*tcpAdapter)
		require.True(t, ok)
		assert.Equal(t, int64(4096), concrete.maxMessageBytes)
		assert.Equal(t, time.Minute, concrete.connectionInactivityTimeout)
		assert.Equal(t, 8, cap(concrete.connectionSemaphore))
	})
}

type stubReadWriteCloser struct {
	reader io.Reader
	writer bytes.Buffer
	closed bool
}

func (s *stubReadWriteCloser) Read(p []byte) (int, error)  { return s.reader.Read(p) }
func (s *stubReadWriteCloser) Write(p []byte) (int, error) { return s.writer.Write(p) }
func (s *stubReadWriteCloser) Close() error                { s.closed = true; return nil }

func TestCappedReadWriteCloser_RejectsOversizedMessage(t *testing.T) {
	t.Parallel()

	t.Run("returns errMessageTooLarge once cap is exhausted", func(t *testing.T) {
		t.Parallel()

		payload := bytes.Repeat([]byte{'x'}, 1024)
		stub := &stubReadWriteCloser{reader: bytes.NewReader(payload)}
		capped := newCappedReadWriteCloser(stub, 16)

		buf := make([]byte, 1024)
		n, err := capped.Read(buf)
		require.NoError(t, err)
		assert.Equal(t, 16, n)

		_, err = capped.Read(buf)
		require.Error(t, err)
		assert.ErrorIs(t, err, errMessageTooLarge)
	})

	t.Run("non-positive limit disables the cap", func(t *testing.T) {
		t.Parallel()

		payload := bytes.Repeat([]byte{'y'}, 1024)
		stub := &stubReadWriteCloser{reader: bytes.NewReader(payload)}
		capped := newCappedReadWriteCloser(stub, 0)

		total := 0
		for {
			buf := make([]byte, 256)
			n, err := capped.Read(buf)
			total += n
			if err != nil {
				assert.ErrorIs(t, err, io.EOF)
				break
			}
		}
		assert.Equal(t, 1024, total)
	})

	t.Run("write and close pass through to underlying conn", func(t *testing.T) {
		t.Parallel()

		stub := &stubReadWriteCloser{reader: bytes.NewReader(nil)}
		capped := newCappedReadWriteCloser(stub, 1024)

		_, err := capped.Write([]byte("hello"))
		require.NoError(t, err)
		assert.Equal(t, "hello", stub.writer.String())

		require.NoError(t, capped.Close())
		assert.True(t, stub.closed)
	})
}

func TestLSPTCPAdapter_BoundsConcurrentConnections(t *testing.T) {
	t.Parallel()

	dependencies := validTCPDependencies(t)
	dependencies.MaxConcurrentConnections = 2

	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)
	concrete, ok := adapter.(*tcpAdapter)
	require.True(t, ok)

	assert.True(t, concrete.acquireConnectionSlot(), "first acquire should succeed")
	assert.True(t, concrete.acquireConnectionSlot(), "second acquire should succeed")
	assert.False(t, concrete.acquireConnectionSlot(), "third acquire should be rejected because the cap is reached")

	concrete.releaseConnectionSlot()
	assert.True(t, concrete.acquireConnectionSlot(), "acquire should succeed once a slot is freed")

	concrete.releaseConnectionSlot()
	concrete.releaseConnectionSlot()
}

func TestLSPTCPAdapter_DrainHandlersWaitsForGoroutines(t *testing.T) {
	t.Parallel()

	dependencies := validTCPDependencies(t)
	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)
	concrete, ok := adapter.(*tcpAdapter)
	require.True(t, ok)

	finished := make(chan struct{})
	concrete.goroutineWG.Go(func() {
		time.Sleep(50 * time.Millisecond)
		close(finished)
	})

	concrete.drainHandlers(t.Context())
	select {
	case <-finished:
	default:
		t.Fatal("drainHandlers returned before goroutine finished")
	}
}

type panickingReadWriteCloser struct{}

func (panickingReadWriteCloser) Read(_ []byte) (int, error)  { panic("forced panic in handler") }
func (panickingReadWriteCloser) Write(_ []byte) (int, error) { return 0, errors.New("write closed") }
func (panickingReadWriteCloser) Close() error                { return nil }

func TestLSPTCPAdapter_RecoversFromHandlerPanic(t *testing.T) {
	t.Parallel()

	recovered := make(chan struct{})
	go func() {
		defer close(recovered)
		defer func() {
			_ = recover()
		}()

		_, _ = newCappedReadWriteCloser(panickingReadWriteCloser{}, 1024).Read(make([]byte, 16))
	}()

	select {
	case <-recovered:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not unwind")
	}

	dependencies := validTCPDependencies(t)
	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)
	concrete, ok := adapter.(*tcpAdapter)
	require.True(t, ok)

	done := make(chan struct{})
	concrete.goroutineWG.Go(func() {
		defer func() {
			_ = recover()
			close(done)
		}()
		panic("simulated handler panic")
	})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("recovery did not complete")
	}

	concrete.drainHandlers(t.Context())
}

func TestLSPTCPAdapter_RejectsOversizedMessage(t *testing.T) {
	t.Parallel()

	dependencies := validTCPDependencies(t)
	dependencies.Addr = "127.0.0.1:0"
	dependencies.MaxMessageBytes = 64
	dependencies.MaxConcurrentConnections = 4
	dependencies.ConnectionInactivityTimeout = 5 * time.Second

	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)
	concrete, ok := adapter.(*tcpAdapter)
	require.True(t, ok)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	serverErr := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverErr <- acceptErr
			return
		}
		defer func() { _ = conn.Close() }()
		capped := newCappedReadWriteCloser(conn, concrete.maxMessageBytes)
		buf := make([]byte, 256)
		_, readErr := io.ReadAtLeast(capped, buf, 200)
		serverErr <- readErr
	}()

	clientConn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = clientConn.Close() }()

	largeHeader := fmt.Sprintf("Content-Length: %d\r\n\r\n", 100*1024*1024*1024)
	_, _ = clientConn.Write([]byte(largeHeader))
	_, _ = clientConn.Write(bytes.Repeat([]byte{'x'}, 1024))

	select {
	case err := <-serverErr:
		require.Error(t, err)
		assert.ErrorIs(t, err, errMessageTooLarge)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not reject oversized message in time")
	}
}

type writeRecorderConn struct {
	net.Conn
	deadline time.Time
	written  []byte
}

func (c *writeRecorderConn) SetWriteDeadline(deadline time.Time) error {
	c.deadline = deadline
	return nil
}

func (c *writeRecorderConn) Write(payload []byte) (int, error) {
	c.written = append(c.written, payload...)
	return len(payload), nil
}

func TestWriteDeadlineConn(t *testing.T) {
	t.Parallel()

	t.Run("sets a write deadline before delegating each write", func(t *testing.T) {
		t.Parallel()

		recorder := &writeRecorderConn{}
		conn := &writeDeadlineConn{Conn: recorder, timeout: 5 * time.Second}

		before := time.Now()
		count, err := conn.Write([]byte("hello"))
		require.NoError(t, err)
		assert.Equal(t, 5, count)
		assert.Equal(t, []byte("hello"), recorder.written)
		assert.False(t, recorder.deadline.IsZero(), "a write deadline is set")
		assert.WithinDuration(t, before.Add(5*time.Second), recorder.deadline, time.Second)
	})

	t.Run("skips the deadline when the timeout is non-positive", func(t *testing.T) {
		t.Parallel()

		recorder := &writeRecorderConn{}
		conn := &writeDeadlineConn{Conn: recorder, timeout: 0}

		_, err := conn.Write([]byte("x"))
		require.NoError(t, err)
		assert.True(t, recorder.deadline.IsZero(), "no deadline is set when the timeout is non-positive")
	})
}

type readRecorderConn struct {
	net.Conn
	deadlines []time.Time
	reads     int
}

func (c *readRecorderConn) SetReadDeadline(deadline time.Time) error {
	c.deadlines = append(c.deadlines, deadline)
	return nil
}

func (c *readRecorderConn) Read(payload []byte) (int, error) {
	c.reads++
	return copy(payload, "x"), nil
}

type failingDeadlineConn struct {
	readRecorderConn
}

func (*failingDeadlineConn) SetReadDeadline(time.Time) error {
	return net.ErrClosed
}

func TestReadDeadlineConn(t *testing.T) {
	t.Parallel()

	t.Run("refreshes the read deadline before every read", func(t *testing.T) {
		t.Parallel()

		recorder := &readRecorderConn{}
		conn := &readDeadlineConn{Conn: recorder, timeout: time.Minute}
		buffer := make([]byte, 4)

		before := time.Now()
		for range 3 {
			count, err := conn.Read(buffer)
			require.NoError(t, err)
			assert.Equal(t, 1, count)
		}

		require.Len(t, recorder.deadlines, 3, "each read sets a fresh deadline")
		assert.Equal(t, 3, recorder.reads)
		for _, deadline := range recorder.deadlines {
			assert.WithinDuration(t, before.Add(time.Minute), deadline, 5*time.Second)
		}
		assert.False(t, recorder.deadlines[2].Before(recorder.deadlines[0]), "later reads never move the deadline backwards")
	})

	t.Run("skips the deadline when the timeout is non-positive", func(t *testing.T) {
		t.Parallel()

		recorder := &readRecorderConn{}
		conn := &readDeadlineConn{Conn: recorder, timeout: 0}

		_, err := conn.Read(make([]byte, 1))
		require.NoError(t, err)
		assert.Empty(t, recorder.deadlines)
	})

	t.Run("fails the read when the deadline cannot be set", func(t *testing.T) {
		t.Parallel()

		failing := &failingDeadlineConn{}
		conn := &readDeadlineConn{Conn: failing, timeout: time.Minute}

		_, err := conn.Read(make([]byte, 1))
		require.ErrorIs(t, err, net.ErrClosed)
		assert.Zero(t, failing.reads, "the read is not attempted without a deadline")
	})
}

func TestNewTCPAdapter_HonoursMaxConnectionsAndVersion(t *testing.T) {
	t.Parallel()

	dependencies := validTCPDependencies(t)
	dependencies.MaxConcurrentConnections = 1
	dependencies.ServerVersion = "1.2.3"

	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)
	concrete, ok := adapter.(*tcpAdapter)
	require.True(t, ok)

	assert.Equal(t, 1, cap(concrete.connectionSemaphore))
	assert.Equal(t, "1.2.3", concrete.serverVersion)
	assert.True(t, concrete.acquireConnectionSlot(), "the first connection takes the only slot")
	assert.False(t, concrete.acquireConnectionSlot(), "a second concurrent connection is rejected")
	concrete.releaseConnectionSlot()
	assert.True(t, concrete.acquireConnectionSlot(), "a released slot is reusable")
	concrete.releaseConnectionSlot()
}

func TestBackoffOnAcceptError(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	acceptErr := errors.New("accept failed")

	assert.Equal(t, minAcceptBackoff, backoffOnAcceptError(ctx, acceptErr, 0),
		"the first error backs off by the minimum")
	assert.Equal(t, 2*minAcceptBackoff, backoffOnAcceptError(ctx, acceptErr, minAcceptBackoff),
		"each subsequent error doubles the backoff")
	assert.Equal(t, maxAcceptBackoff, backoffOnAcceptError(ctx, acceptErr, maxAcceptBackoff),
		"the backoff is capped at the maximum")
}

func TestLogConnectionClose(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		logConnectionClose(context.Background(), "203.0.113.7:5000", errMessageTooLarge)
		logConnectionClose(context.Background(), "203.0.113.7:5000", errors.New("connection reset"))
		logConnectionClose(context.Background(), "203.0.113.7:5000", nil)
	})
}

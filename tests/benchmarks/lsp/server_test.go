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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	buildTimeout       = 20 * time.Minute
	shutdownTimeout    = 5 * time.Second
	exitTimeout        = 10 * time.Second
	stderrTailBytes    = 16 << 10
	runtimeSampleLimit = 10 * time.Second
)

var (
	errAnalysisTimeout = errors.New("analysis wait timed out")
)

func buildServerBinary(t *testing.T, config benchConfig) string {
	t.Helper()
	if config.binary != "" {
		absolute, err := filepath.Abs(config.binary)
		require.NoError(t, err)
		info, err := os.Stat(absolute)
		require.NoError(t, err, "prebuilt pikopls binary")
		require.False(t, info.IsDir(), "lsp.binary must be a file")
		return absolute
	}
	output := filepath.Join(t.TempDir(), "pikopls")
	ctx, cancel := context.WithTimeoutCause(t.Context(), buildTimeout, errors.New("building pikopls timed out"))
	defer cancel()
	command := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", output, ".")
	command.Dir = filepath.Join(config.repoRoot, "cmd", "pikopls")
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK="+filepath.Join(config.repoRoot, "go.work"))
	combined, err := command.CombinedOutput()
	require.NoError(t, err, "building pikopls: %s", combined)
	return output
}

type serverProcess struct {
	startedAt  time.Time
	command    *exec.Cmd
	client     *lspClient
	events     *eventLog
	stdinWrite *os.File
	stdoutRead *os.File
	stderrFile *os.File
	waitDone   chan struct{}
	pprof      *pprofEndpoint
	documents  map[string]*openDocument
	waitErr    error
	stopOnce   sync.Once
	pid        int
}

type openDocument struct {
	text    string
	version int32
}

type serverOptions struct {
	binary      string
	workDir     string
	serverCPUs  string
	goMemLimit  string
	logDir      string
	idleRelease time.Duration
	pprof       bool
	goplsBridge bool
}

func startServer(t *testing.T, options serverOptions) *serverProcess {
	t.Helper()
	arguments := []string{}
	if options.idleRelease > 0 {
		arguments = append(arguments, "--idle-release="+options.idleRelease.String())
	}
	if options.goplsBridge {
		arguments = append(arguments, "--gopls-bridge")
	}
	var pprofAddress string
	if options.pprof {
		port := freeLoopbackPort(t)
		arguments = append(arguments, "--pprof", "--pprof-port="+strconv.Itoa(port))
		pprofAddress = net.JoinHostPort("localhost", strconv.Itoa(port))
	}
	executable := options.binary
	if options.serverCPUs != "" {
		if tasksetPath, err := exec.LookPath("taskset"); err == nil {
			arguments = append([]string{"-c", options.serverCPUs, options.binary}, arguments...)
			executable = tasksetPath
		} else {
			t.Logf("taskset not found; pikopls runs unpinned")
		}
	}

	stdinRead, stdinWrite, err := os.Pipe()
	require.NoError(t, err)
	stdoutRead, stdoutWrite, err := os.Pipe()
	require.NoError(t, err)
	stderrFile, err := os.CreateTemp(options.logDir, "pikopls-stderr-*.log")
	require.NoError(t, err)

	command := exec.CommandContext(context.WithoutCancel(t.Context()), executable, arguments...) //nolint:gosec // benchmark launches the binary it was given
	command.Dir = options.workDir
	command.Stdin = stdinRead
	command.Stdout = stdoutWrite
	command.Stderr = stderrFile
	command.Env = serverEnvironment(options.goMemLimit)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	startedAt := time.Now()
	startErr := command.Start()
	_ = stdinRead.Close()
	_ = stdoutWrite.Close()
	if startErr != nil {
		_ = stdinWrite.Close()
		_ = stdoutRead.Close()
		_ = stderrFile.Close()
		require.NoError(t, startErr, "starting pikopls")
	}

	events := newEventLog()
	server := &serverProcess{
		startedAt:  startedAt,
		command:    command,
		events:     events,
		stdinWrite: stdinWrite,
		stdoutRead: stdoutRead,
		stderrFile: stderrFile,
		waitDone:   make(chan struct{}),
		documents:  make(map[string]*openDocument),
		pid:        command.Process.Pid,
	}
	if pprofAddress != "" {
		server.pprof = newPprofEndpoint(pprofAddress)
	}
	go func() {
		server.waitErr = command.Wait()
		close(server.waitDone)
	}()
	server.client = newLSPClient(stdoutRead, stdinWrite, events)
	t.Cleanup(func() { server.stop(t) })
	return server
}

func serverEnvironment(goMemLimit string) []string {
	environment := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "PIKO_LSP_DRIVER", "PIKO_LSP_TCP_ADDR", "GOMEMLIMIT":
			continue
		}
		environment = append(environment, entry)
	}
	if goMemLimit != "" {
		environment = append(environment, "GOMEMLIMIT="+goMemLimit)
	}
	return environment
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok)
	require.NoError(t, listener.Close())
	return address.Port
}

func (s *serverProcess) stop(t *testing.T) {
	t.Helper()
	s.stopOnce.Do(func() {
		select {
		case <-s.waitDone:
		default:
			s.shutdownGracefully()
		}
		select {
		case <-s.waitDone:
		case <-time.After(exitTimeout):
			t.Logf("pikopls %d did not exit after shutdown; killing it", s.pid)
		}
		_ = syscall.Kill(-s.pid, syscall.SIGKILL)
		<-s.waitDone
		_ = s.stdinWrite.Close()
		_ = s.stdoutRead.Close()
		<-s.client.readerDone
		<-s.client.replierDone
		_ = s.stderrFile.Close()
		if s.pprof != nil {
			s.pprof.client.CloseIdleConnections()
		}
	})
}

func (s *serverProcess) shutdownGracefully() {
	ctx, cancel := context.WithTimeoutCause(context.Background(), shutdownTimeout, errors.New("pikopls shutdown timed out"))
	defer cancel()
	if _, err := s.client.Call(ctx, "shutdown", nil); err != nil {
		return
	}
	_ = s.client.Notify(ctx, "exit", nil)
	_ = s.stdinWrite.Close()
}

func (s *serverProcess) stderrTail() string {
	info, err := s.stderrFile.Stat()
	if err != nil {
		return ""
	}
	offset := max(0, info.Size()-stderrTailBytes)
	buffer := make([]byte, info.Size()-offset)
	if _, err := s.stderrFile.ReadAt(buffer, offset); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	return string(buffer)
}

func (s *serverProcess) initialise(ctx context.Context, rootPath string) error {
	params := map[string]any{
		"processId": os.Getpid(),
		"rootUri":   fileURI(rootPath),
		"workspaceFolders": []map[string]string{
			{"uri": fileURI(rootPath), "name": filepath.Base(rootPath)},
		},
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"synchronization":    map[string]any{"didSave": true, "dynamicRegistration": true},
				"publishDiagnostics": map[string]any{"versionSupport": true},
				"completion":         map[string]any{"completionItem": map[string]any{"snippetSupport": true}},
				"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
			},
			"workspace": map[string]any{
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
				"workspaceFolders":      true,
				"configuration":         true,
			},
		},
	}
	if _, err := s.client.Call(ctx, "initialize", params); err != nil {
		return fmt.Errorf("initialise: %w", err)
	}
	return s.client.Notify(ctx, "initialized", map[string]any{})
}

func languageFor(path string) string {
	switch filepath.Ext(path) {
	case ".go":
		return "go"
	case ".pkc":
		return "pkc"
	}
	return "pk"
}

func (s *serverProcess) openFile(ctx context.Context, path string) error {
	content, err := os.ReadFile(path) //nolint:gosec // fixture file under a temporary directory
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	s.documents[path] = &openDocument{text: string(content), version: 1}
	return s.client.Notify(ctx, "textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri":        fileURI(path),
			"languageId": languageFor(path),
			"version":    1,
			"text":       string(content),
		},
	})
}

func (s *serverProcess) closeFile(ctx context.Context, path string) error {
	delete(s.documents, path)
	return s.client.Notify(ctx, "textDocument/didClose", map[string]any{
		"textDocument": map[string]any{"uri": fileURI(path)},
	})
}

func (s *serverProcess) replaceText(ctx context.Context, path, text string) (int32, time.Time, error) {
	document, open := s.documents[path]
	if !open {
		return 0, time.Time{}, fmt.Errorf("%s is not open", path)
	}
	document.version++
	document.text = text
	sentAt := time.Now()
	err := s.client.Notify(ctx, "textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": fileURI(path), "version": document.version},
		"contentChanges": []map[string]any{{"text": text}},
	})
	return document.version, sentAt, err
}

func (s *serverProcess) saveFile(ctx context.Context, path string) error {
	document, open := s.documents[path]
	if !open {
		return fmt.Errorf("%s is not open", path)
	}
	if err := os.WriteFile(path, []byte(document.text), 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := s.client.Notify(ctx, "textDocument/didSave", map[string]any{
		"textDocument": map[string]any{"uri": fileURI(path)},
		"text":         document.text,
	}); err != nil {
		return err
	}
	return s.client.Notify(ctx, "workspace/didChangeWatchedFiles", map[string]any{
		"changes": []map[string]any{{"uri": fileURI(path), "type": 2}},
	})
}

func (s *serverProcess) waitAnalysed(ctx context.Context, timeout time.Duration, path string, version int32, after time.Time) error {
	waitContext, cancel := context.WithTimeoutCause(ctx, timeout,
		fmt.Errorf("%w: no analysis of %s version %d within %s", errAnalysisTimeout, filepath.Base(path), version, timeout))
	defer cancel()
	return s.events.waitFor(waitContext, func() bool { return s.events.satisfied(path, version, after) })
}

func (s *serverProcess) waitAllAnalysed(ctx context.Context, timeout time.Duration, paths []string, after time.Time) error {
	waitContext, cancel := context.WithTimeoutCause(ctx, timeout,
		fmt.Errorf("%w: not every one of %d documents was analysed within %s", errAnalysisTimeout, len(paths), timeout))
	defer cancel()
	return s.events.waitFor(waitContext, func() bool {
		for _, path := range paths {
			if !s.events.satisfied(path, 0, after) {
				return false
			}
		}
		return true
	})
}

func (s *serverProcess) dumpGoroutines(destination string) error {
	select {
	case <-s.waitDone:
		return errors.New("pikopls already exited")
	default:
	}
	if err := syscall.Kill(s.pid, syscall.SIGQUIT); err != nil {
		return fmt.Errorf("sending SIGQUIT: %w", err)
	}
	select {
	case <-s.waitDone:
	case <-time.After(exitTimeout):
		return errors.New("pikopls did not exit after SIGQUIT")
	}
	content, err := os.ReadFile(s.stderrFile.Name())
	if err != nil {
		return fmt.Errorf("reading pikopls stderr: %w", err)
	}
	return os.WriteFile(destination, content, 0o600)
}

func (s *serverProcess) positionRequest(ctx context.Context, method, path string, line, character int) (json.RawMessage, error) {
	return s.client.Call(ctx, method, map[string]any{
		"textDocument": map[string]any{"uri": fileURI(path)},
		"position":     map[string]any{"line": line, "character": character},
	})
}

func TestWaitAllAnalysedReportsATimeoutInsteadOfHanging(t *testing.T) {
	server := &serverProcess{events: newEventLog()}
	after := time.Now()
	complete, err := json.Marshal(map[string]any{"uri": fileURI("/tmp/a.pk"), "version": 1})
	require.NoError(t, err)
	server.events.recordNotification(methodAnalysisComplete, complete, after.Add(time.Millisecond))

	err = server.waitAllAnalysed(t.Context(), 20*time.Millisecond, []string{"/tmp/a.pk", "/tmp/b.pk"}, after)
	require.ErrorIs(t, err, errAnalysisTimeout)

	require.NoError(t, server.waitAllAnalysed(t.Context(), time.Second, []string{"/tmp/a.pk"}, after))
}

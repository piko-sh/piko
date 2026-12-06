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

package inspector_domain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"golang.org/x/sync/singleflight"
	"piko.sh/json"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// toolchainProbeTimeout bounds one go env run, which may download the toolchain the
	// module's go.mod selects.
	toolchainProbeTimeout = 2 * time.Minute

	// maxToolchainProbeEntries bounds how many probe results the memo keeps.
	maxToolchainProbeEntries = 64

	// toolchainUnavailablePrefix marks a key component computed without a go command.
	toolchainUnavailablePrefix = "toolchain-unavailable\x1f"

	// maxToolchainProbeStderrBytes bounds how much of go env's standard error a failed probe
	// reports.
	maxToolchainProbeStderrBytes = 16 * 1024

	// maxToolchainProbeStdoutBytes limits the standard output retained from go env.
	maxToolchainProbeStdoutBytes = 1 << 20

	// toolchainProbeWaitDelay bounds the wait for go env to exit after cancellation or for
	// its pipes to close after exit.
	toolchainProbeWaitDelay = 5 * time.Second
)

var (
	// toolchainProbeVariables lists the go env variables that identify the toolchain.
	toolchainProbeVariables = []string{"GOVERSION", "GOROOT", "GOFLAGS", "GOEXPERIMENT"}

	// errToolchainProbeTimeout is the cause recorded when go env exceeds its time limit.
	errToolchainProbeTimeout = errors.New("go env exceeded the toolchain probe timeout")

	// errToolchainProbeOutputTruncated reports that go env exceeded the standard output
	// limit.
	errToolchainProbeOutputTruncated = errors.New("go env output exceeded the toolchain probe limit")
)

// toolchainProbeKey identifies one memoised probe result.
type toolchainProbeKey struct {
	// goBinary is the resolved path of the go command.
	goBinary string

	// moduleRoot is the directory the probe runs in.
	moduleRoot string

	// goBinaryModTimeNano is the go command's modification time in nanoseconds.
	goBinaryModTimeNano int64

	// goModHash is the xxhash of the module's go.mod, which selects the toolchain.
	goModHash uint64
}

// toolchainProbeRunner runs go env and returns its JSON output.
type toolchainProbeRunner func(ctx context.Context, goBinary, directory string, environment []string) ([]byte, error)

// toolchainProbe identifies the Go toolchain selected for a module. It caches results by
// Go executable identity, module root and go.mod contents.
type toolchainProbe struct {
	// run executes go env. Tests replace it.
	run toolchainProbeRunner

	// lookPath resolves the go command. Tests replace it.
	lookPath func(file string) (string, error)

	// resolvedGo holds the last successful go command lookup and the PATH it was made under.
	resolvedGo atomic.Pointer[goCommandLookup]

	// entries holds memoised identities.
	entries map[toolchainProbeKey]string

	// flights shares one go env run among concurrent probes of the same key.
	flights singleflight.Group

	// missingGoWarning limits the missing-command warning to once per probe.
	missingGoWarning sync.Once

	// timeout bounds one go env run.
	timeout time.Duration

	// mu guards entries.
	mu sync.Mutex
}

// goCommandLookup is a resolved go command and the PATH it was resolved under.
type goCommandLookup struct {
	// searchPath is the PATH the lookup searched.
	searchPath string

	// binary is the resolved go command.
	binary string
}

// newToolchainProbe creates a probe that runs the go command on PATH.
//
// Returns *toolchainProbe which is ready for use.
func newToolchainProbe() *toolchainProbe {
	return &toolchainProbe{
		run:              runGoEnv,
		lookPath:         exec.LookPath,
		resolvedGo:       atomic.Pointer[goCommandLookup]{},
		entries:          make(map[toolchainProbeKey]string),
		flights:          singleflight.Group{},
		missingGoWarning: sync.Once{},
		timeout:          toolchainProbeTimeout,
		mu:               sync.Mutex{},
	}
}

// identity identifies the toolchain selected for a module.
//
// A missing go command triggers one warning per probe.
//
// Takes config (inspector_dto.Config) which supplies the module root and the loader's
// environment overrides.
// Takes goMod ([]byte) which is the module's go.mod, nil when absent.
//
// Returns string which identifies the toolchain, or the running binary's version under a
// distinct prefix when no go command is available.
// Returns error when the caller stops waiting, go env fails or its output cannot be
// decoded.
func (p *toolchainProbe) identity(ctx context.Context, config inspector_dto.Config, goMod []byte) (string, error) {
	ctx, l := logger_domain.From(ctx, log)
	goBinary, err := p.goCommand()
	if err != nil {
		p.missingGoWarning.Do(func() {
			l.Warn(ctx, "No go command on PATH; the type universe key uses the running binary's Go version",
				logger_domain.Error(err))
		})
		return toolchainUnavailablePrefix + runtime.Version(), nil
	}
	var goBinaryModTimeNano int64
	if info, statErr := os.Stat(goBinary); statErr == nil {
		goBinaryModTimeNano = info.ModTime().UnixNano()
	}
	key := toolchainProbeKey{
		goBinary:            goBinary,
		moduleRoot:          config.BaseDir,
		goBinaryModTimeNano: goBinaryModTimeNano,
		goModHash:           xxhash.Sum64(goMod),
	}

	if cached, ok := p.cachedIdentity(key); ok {
		return cached, nil
	}

	flightKey := fmt.Sprintf("%s\x1f%s\x1f%d\x1f%d", key.goBinary, key.moduleRoot, key.goBinaryModTimeNano, key.goModHash)
	return awaitFlight(ctx, &p.flights, flightKey, func(probeCtx context.Context) (string, error) {
		return p.probe(probeCtx, key, goBinary, config)
	})
}

// probe shares a bounded go env invocation and caches the reported toolchain identity.
// Cancelling one caller does not cancel a shared probe.
//
// Takes key (toolchainProbeKey) which identifies the result.
// Takes goBinary (string) which is the resolved go command.
// Takes config (inspector_dto.Config) which supplies the module root and environment.
//
// Returns string which identifies the toolchain.
// Returns error when go env fails or its output cannot be read.
//
// Concurrency: The probe lock protects cached identities.
func (p *toolchainProbe) probe(ctx context.Context, key toolchainProbeKey, goBinary string, config inspector_dto.Config) (string, error) {
	if cached, ok := p.cachedIdentity(key); ok {
		return cached, nil
	}
	probeCtx, cancel := context.WithTimeoutCause(ctx, p.timeout, errToolchainProbeTimeout)
	defer cancel()
	output, err := p.run(probeCtx, goBinary, config.BaseDir, loaderEnvironment(config))
	if err != nil {
		if cause := context.Cause(probeCtx); cause != nil {
			return "", fmt.Errorf("probing the go toolchain in %s: %w: %w", config.BaseDir, cause, err)
		}
		return "", fmt.Errorf("probing the go toolchain in %s: %w", config.BaseDir, err)
	}
	identity, err := formatToolchainIdentity(output)
	if err != nil {
		return "", fmt.Errorf("reading go env output in %s: %w", config.BaseDir, err)
	}

	p.mu.Lock()
	if len(p.entries) >= maxToolchainProbeEntries {
		clear(p.entries)
	}
	p.entries[key] = identity
	p.mu.Unlock()
	return identity, nil
}

// goCommand resolves the go command and reuses the last successful lookup while PATH is
// unchanged.
//
// Calls that overlap may each search PATH and safely update the cached result.
//
// Returns string which is the resolved go command.
// Returns error when no go command is on PATH.
func (p *toolchainProbe) goCommand() (string, error) {
	searchPath := os.Getenv("PATH")
	if cached := p.resolvedGo.Load(); cached != nil && cached.searchPath == searchPath {
		return cached.binary, nil
	}
	binary, err := p.lookPath("go")
	if err != nil {
		return "", fmt.Errorf("resolving the go command: %w", err)
	}
	p.resolvedGo.Store(&goCommandLookup{searchPath: searchPath, binary: binary})
	return binary, nil
}

// cachedIdentity returns the memoised identity for a key.
//
// Takes key (toolchainProbeKey) which identifies the result.
//
// Returns string which is the identity.
// Returns bool which is true when the key was memoised.
//
// Concurrency: The probe lock protects cached identities.
func (p *toolchainProbe) cachedIdentity(key toolchainProbeKey) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	identity, ok := p.entries[key]
	return identity, ok
}

// boundedOutput keeps the first bytes written to it, up to a limit, and records whether
// more were written.
type boundedOutput struct {
	// buffer holds the kept bytes.
	buffer bytes.Buffer

	// limit is how many bytes are kept.
	limit int

	// truncated is true once a write went past the limit.
	truncated bool
}

// Write keeps what fits under the limit and reports the whole write as consumed, so the
// writer never fails the command.
//
// Takes data ([]byte) which is written.
//
// Returns int which is len(data).
// Returns error which is always nil.
func (o *boundedOutput) Write(data []byte) (int, error) {
	room := max(o.limit-o.buffer.Len(), 0)
	kept := data
	if len(kept) > room {
		o.truncated = true
		kept = kept[:room]
	}
	_, _ = o.buffer.Write(kept)
	return len(data), nil
}

// String returns the kept output, trimmed, noting a truncation.
//
// Returns string which is the output.
func (o *boundedOutput) String() string {
	kept := string(bytes.TrimSpace(o.buffer.Bytes()))
	if o.truncated {
		return kept + " (output truncated)"
	}
	return kept
}

// formatToolchainIdentity renders go env's JSON output in a fixed order.
//
// Takes output ([]byte) which is go env -json's output.
//
// Returns string which lists the probed variables in name order. Missing variables have
// empty values.
// Returns error when the output cannot be decoded into a map of strings.
func formatToolchainIdentity(output []byte) (string, error) {
	values := make(map[string]string, len(toolchainProbeVariables))
	if err := json.Unmarshal(output, &values); err != nil {
		return "", fmt.Errorf("decoding go env output: %w", err)
	}
	names := slices.Sorted(slices.Values(toolchainProbeVariables))
	fields := make([]string, 0, len(names))
	for _, name := range names {
		fields = append(fields, name+"="+values[name]+"\x1f")
	}
	return strings.Join(fields, ""), nil
}

// runGoEnv runs go env -json for the toolchain variables.
//
// Takes goBinary (string) which is the resolved go command.
// Takes directory (string) which is the module root.
// Takes environment ([]string) which is the loader's environment.
//
// Returns []byte which is the command's standard output.
// Returns error when go env fails or its standard output exceeds
// maxToolchainProbeStdoutBytes.
func runGoEnv(ctx context.Context, goBinary, directory string, environment []string) ([]byte, error) {
	command := exec.CommandContext(ctx, goBinary, append([]string{"env", "-json"}, toolchainProbeVariables...)...) //nolint:gosec // the binary comes from exec.LookPath and the arguments are constants
	command.Dir = directory
	command.Env = environment
	command.WaitDelay = toolchainProbeWaitDelay
	stdout := &boundedOutput{buffer: bytes.Buffer{}, limit: maxToolchainProbeStdoutBytes, truncated: false}
	stderr := &boundedOutput{buffer: bytes.Buffer{}, limit: maxToolchainProbeStderrBytes, truncated: false}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("go env: %w: %s", err, stderr.String())
	}
	if stdout.truncated {
		return nil, fmt.Errorf("go env: %w (%d bytes)", errToolchainProbeOutputTruncated, maxToolchainProbeStdoutBytes)
	}
	return stdout.buffer.Bytes(), nil
}

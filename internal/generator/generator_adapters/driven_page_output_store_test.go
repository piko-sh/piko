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

package generator_adapters

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/safedisk"
)

var (
	reuseScenarioPages = []string{"index", "about", "blog"}
)

type keyedEmitterFactory struct {
	bodies  map[string]string
	emitted atomic.Int64
	mu      sync.Mutex
}

func (f *keyedEmitterFactory) NewEmitter() generator_domain.CodeEmitterPort {
	return &keyedEmitter{factory: f}
}

func (f *keyedEmitterFactory) body(hashedName string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[hashedName]
}

type keyedEmitter struct {
	factory *keyedEmitterFactory
}

func (e *keyedEmitter) EmitCode(_ context.Context, _ *annotator_dto.AnnotationResult, _ *optimisation.Result, request generator_dto.GenerateRequest) ([]byte, []*ast_domain.Diagnostic, error) {
	e.factory.emitted.Add(1)
	return expectedPageContent(request.PackageName, e.factory.body(request.HashedName)), nil, nil
}

func (*keyedEmitter) EmissionStats() generator_dto.EmissionStats {
	return generator_dto.EmissionStats{ComponentsEmitted: 1}
}

func expectedPageContent(packageName, body string) []byte {
	return fmt.Appendf(nil, "package %s\n\nconst body = %q\n", packageName, body)
}

type reuseScenario struct {
	*commitScenario
	emitters *keyedEmitterFactory
	identity string
}

func newReuseScenario(t *testing.T) *reuseScenario {
	t.Helper()
	scenario := &reuseScenario{
		commitScenario: newCommitScenario(t),
		emitters:       &keyedEmitterFactory{bodies: map[string]string{}},
		identity:       "build-a",
	}
	scenario.commitScenario.emitters = scenario.emitters
	scenario.reuse = scenario.newReuse
	scenario.entryKeys = map[string]string{}
	for _, page := range reuseScenarioPages {
		scenario.setBody(page, page+" v1")
	}
	return scenario
}

func (s *reuseScenario) newReuse(t *testing.T) *generator_domain.PageOutputReuse {
	t.Helper()
	cacheDir := filepath.Join(s.baseDir, ".piko", "cache", "generator")
	require.NoError(t, os.MkdirAll(cacheDir, 0o750))
	project, err := safedisk.NewNoOpSandbox(s.baseDir, safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = project.Close() })
	cache, err := safedisk.NewNoOpSandbox(cacheDir, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cache.Close() })
	store, err := NewSandboxPageOutputStore(project, cache)
	require.NoError(t, err)
	reuse, err := generator_domain.NewPageOutputReuse(store, s.identity)
	require.NoError(t, err)
	return reuse
}

func (s *reuseScenario) hashedName(page string) string {
	return "pages_" + page + "_1a2b3c4d"
}

func (s *reuseScenario) setBody(page, body string) {
	s.emitters.mu.Lock()
	s.emitters.bodies[s.hashedName(page)] = body
	s.emitters.mu.Unlock()
	s.entryKeys[s.hashedName(page)] = "entry:" + body
}

func (s *reuseScenario) pagePath(page string) string {
	return filepath.Join(s.baseDir, "dist", "pages", s.hashedName(page), "generated.go")
}

func (s *reuseScenario) ledgerPath() string {
	return filepath.Join(s.baseDir, ".piko", "cache", "generator", pageOutputLedgerFileName)
}

func (s *reuseScenario) rebuild(t *testing.T) (int64, error) {
	t.Helper()
	before := s.emitters.emitted.Load()
	err := s.build(t, "first", true)
	return s.emitters.emitted.Load() - before, err
}

func (s *reuseScenario) modTimes(t *testing.T) map[string]time.Time {
	t.Helper()
	times := make(map[string]time.Time, len(reuseScenarioPages))
	for _, page := range reuseScenarioPages {
		info, err := os.Stat(s.pagePath(page))
		require.NoError(t, err)
		times[page] = info.ModTime()
	}
	return times
}

func (s *reuseScenario) requirePagesAsEmitted(t *testing.T) {
	t.Helper()
	for _, page := range reuseScenarioPages {
		content, err := os.ReadFile(s.pagePath(page))
		require.NoError(t, err)
		assert.Equal(t, string(expectedPageContent(s.hashedName(page), s.emitters.body(s.hashedName(page)))), string(content), page)
	}
}

func TestPageOutputReuse_UnchangedRebuildEmitsAndWritesNoPage(t *testing.T) {
	scenario := newReuseScenario(t)
	emitted, err := scenario.rebuild(t)
	require.NoError(t, err)
	require.Equal(t, int64(3), emitted)
	before := scenario.modTimes(t)
	manifestBefore := scenario.lastManifest.Content

	emitted, err = scenario.rebuild(t)

	require.NoError(t, err)
	assert.Zero(t, emitted, "a fresh process emits no unchanged page")
	assert.Equal(t, manifestBefore, scenario.lastManifest.Content, "reused pages feed the manifest as emitted ones do")
	assert.Len(t, scenario.lastStaged.Manifest.Pages, 3)
	assert.Equal(t, before, scenario.modTimes(t), "no page file is written")
	assert.Equal(t, 3, scenario.lastStaged.ReusedOutputs)
	for _, file := range scenario.lastStaged.ArtefactFiles {
		assert.Equal(t, "dist/piko_register.go", file.Path, "only the register file is staged")
	}
	scenario.requirePagesAsEmitted(t)
	assert.Contains(t, scenario.registry.snapshot()["pk-js/pages/index.js"], "hello", "a reused page still publishes its client script")
}

func TestPageOutputReuse_ATemplateEditRegeneratesOnlyThatPage(t *testing.T) {
	scenario := newReuseScenario(t)
	_, err := scenario.rebuild(t)
	require.NoError(t, err)
	before := scenario.modTimes(t)

	scenario.setBody("about", "about v2")
	emitted, err := scenario.rebuild(t)

	require.NoError(t, err)
	assert.Equal(t, int64(1), emitted)
	after := scenario.modTimes(t)
	assert.Equal(t, before["index"], after["index"])
	assert.Equal(t, before["blog"], after["blog"])
	assert.NotEqual(t, before["about"], after["about"])
	scenario.requirePagesAsEmitted(t)
}

func TestPageOutputReuse_AManuallyEditedOutputIsRestored(t *testing.T) {
	scenario := newReuseScenario(t)
	_, err := scenario.rebuild(t)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(scenario.pagePath("blog"), []byte("package edited\n"), 0o600))

	emitted, err := scenario.rebuild(t)

	require.NoError(t, err)
	assert.Equal(t, int64(1), emitted)
	scenario.requirePagesAsEmitted(t)
}

func TestPageOutputReuse_AnEditKeepingSizeAndContentShapeIsStillCaught(t *testing.T) {
	scenario := newReuseScenario(t)
	_, err := scenario.rebuild(t)
	require.NoError(t, err)
	original, err := os.ReadFile(scenario.pagePath("index"))
	require.NoError(t, err)
	edited := []byte(string(original[:len(original)-3]) + "X\"\n")
	require.Len(t, edited, len(original))
	require.NoError(t, os.WriteFile(scenario.pagePath("index"), edited, 0o600))

	emitted, err := scenario.rebuild(t)

	require.NoError(t, err)
	assert.Equal(t, int64(1), emitted, "a same-size edit changes the modification time")
	scenario.requirePagesAsEmitted(t)
}

func TestPageOutputReuse_ABuildOrPolicyChangeRegeneratesEverything(t *testing.T) {
	t.Run("piko build", func(t *testing.T) {
		scenario := newReuseScenario(t)
		_, err := scenario.rebuild(t)
		require.NoError(t, err)
		scenario.identity = "build-b"

		emitted, err := scenario.rebuild(t)

		require.NoError(t, err)
		assert.Equal(t, int64(3), emitted)
	})
	t.Run("emission policy", func(t *testing.T) {
		scenario := newReuseScenario(t)
		_, err := scenario.rebuild(t)
		require.NoError(t, err)
		hoisting := generator_dto.ProductionPolicy(generator_dto.EmissionSettings{StaticHoisting: true})
		scenario.policy = &hoisting

		emitted, err := scenario.rebuild(t)

		require.NoError(t, err)
		assert.Equal(t, int64(3), emitted)
	})
}

func TestPageOutputReuse_ACorruptLedgerIsIgnored(t *testing.T) {
	scenario := newReuseScenario(t)
	_, err := scenario.rebuild(t)
	require.NoError(t, err)
	ledger, err := os.ReadFile(scenario.ledgerPath())
	require.NoError(t, err)
	ledger[len(ledger)/2] ^= 0xff
	require.NoError(t, os.WriteFile(scenario.ledgerPath(), ledger, 0o600))

	emitted, err := scenario.rebuild(t)
	require.NoError(t, err)
	assert.Equal(t, int64(3), emitted, "a corrupt ledger is never trusted")

	emitted, err = scenario.rebuild(t)
	require.NoError(t, err)
	assert.Zero(t, emitted, "the rewritten ledger is trusted again")
	scenario.requirePagesAsEmitted(t)
}

func TestPageOutputReuse_AFailedCommitNeverRecordsItsOutputs(t *testing.T) {
	counting := newReuseScenario(t)
	_, err := counting.rebuild(t)
	require.NoError(t, err)
	counting.setBody("index", "index v2")
	counting.plan.writes.Store(0)
	_, err = counting.rebuild(t)
	require.NoError(t, err)
	totalWrites := counting.plan.writes.Load()
	require.Positive(t, totalWrites)

	var preCommit, postCommit int
	for position := int64(1); position <= totalWrites; position++ {
		scenario := newReuseScenario(t)
		_, err := scenario.rebuild(t)
		require.NoError(t, err)
		ledgerBefore, err := os.ReadFile(scenario.ledgerPath())
		require.NoError(t, err)

		scenario.setBody("index", "index v2")
		scenario.plan.writes.Store(0)
		scenario.plan.failAt = position
		_, err = scenario.rebuild(t)
		require.ErrorIs(t, err, errInjectedFault, "write position %d", position)
		indexAfter, err := os.ReadFile(scenario.pagePath("index"))
		require.NoError(t, err)
		if string(indexAfter) == string(expectedPageContent(scenario.hashedName("index"), "index v2")) {
			postCommit++
		} else {
			preCommit++
			ledgerAfter, readErr := os.ReadFile(scenario.ledgerPath())
			require.NoError(t, readErr)
			assert.Equal(t, ledgerBefore, ledgerAfter, "%v: a generation that did not commit records nothing", scenario.plan.failure)
		}

		scenario.plan.failAt = 0
		emitted, err := scenario.rebuild(t)
		require.NoError(t, err, "write position %d", position)
		assert.LessOrEqual(t, emitted, int64(1), "write position %d: only the edited page can need emitting", position)
		scenario.requirePagesAsEmitted(t)

		emitted, err = scenario.rebuild(t)
		require.NoError(t, err)
		assert.Zero(t, emitted, "write position %d: the recovered ledger is trusted", position)
	}
	assert.Positive(t, preCommit)
	assert.Positive(t, postCommit)
	t.Logf("%d write positions: %d before the commit point, %d after it", totalWrites, preCommit, postCommit)
}

func TestSandboxPageOutputStore_ErrorsNameTheFileAndKeepTheCause(t *testing.T) {
	project, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	store, err := NewSandboxPageOutputStore(project, cache)
	require.NoError(t, err)

	_, _, err = store.DigestOutput("dist/pages/missing.go")
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Contains(t, err.Error(), "dist/pages/missing.go")

	_, err = store.ReadLedger(t.Context())
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Contains(t, err.Error(), pageOutputLedgerFileName)
}

func TestSandboxPageOutputStore_DigestOutputRefusesAFileBeyondTheConfiguredBound(t *testing.T) {
	projectDirectory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDirectory, "page.go"), []byte("package page\n"), 0o600))
	project, err := safedisk.NewNoOpSandbox(projectDirectory, safedisk.ModeReadOnly)
	require.NoError(t, err)
	cache, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)

	bounded, err := NewSandboxPageOutputStore(project, cache, WithMaxPageOutputFileBytes(4))
	require.NoError(t, err)
	_, _, err = bounded.DigestOutput("page.go")
	require.ErrorIs(t, err, safedisk.ErrFileExceedsLimit)
	assert.Contains(t, err.Error(), "page.go")

	unbounded, err := NewSandboxPageOutputStore(project, cache, WithMaxPageOutputFileBytes(0))
	require.NoError(t, err)
	stat, digest, err := unbounded.DigestOutput("page.go")
	require.NoError(t, err)
	assert.Equal(t, int64(len("package page\n")), stat.Size)
	assert.NotZero(t, digest)
}

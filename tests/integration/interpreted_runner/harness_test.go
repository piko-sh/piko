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

package interpreted_test

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/caller"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/wdk/interp/interp_provider_pipit"
	"piko.sh/piko/wdk/json"
	"piko.sh/piko/wdk/logger"
	"pipit.sh/pipit"
)

var (
	updateGoldenFiles = flag.Bool("update", false, "Update golden files")
)

type testCase struct {
	Name string
	Path string
}

type TemplaterTestSpec struct {
	Description           string         `json:"description"`
	RequestURL            string         `json:"requestURL"`
	ErrorContains         string         `json:"errorContains,omitempty"`
	ErrorContainsAll      []string       `json:"errorContainsAll,omitempty"`
	ExpectedStatus        int            `json:"expectedStatus,omitempty"`
	IsFragment            bool           `json:"isFragment,omitempty"`
	ShouldError           bool           `json:"shouldError,omitempty"`
	ShouldGenerateError   bool           `json:"shouldGenerateError,omitempty"`
	RegisteredPackages    bool           `json:"registeredPackages,omitempty"`
	CrossPackageNamedType bool           `json:"crossPackageNamedType,omitempty"`
	CrossPackageTimeField bool           `json:"crossPackageTimeField,omitempty"`
	DeclaredPackageNames  bool           `json:"declaredPackageNames,omitempty"`
	ExperimentalPrerender bool           `json:"experimentalPrerendering,omitempty"`
	ConcurrentRequests    int            `json:"concurrentRequests,omitempty"`
	ExpectedRenderCounts  map[string]int `json:"expectedRenderCounts,omitempty"`
	ExpectedCookies       []string       `json:"expectedCookies,omitempty"`
}

type renderProbe struct {
	mutex  sync.Mutex
	counts map[string]int
}

func (p *renderProbe) count(name string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.counts[name]++
}

func (p *renderProbe) reset() {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.counts = map[string]int{}
}

func (p *renderProbe) snapshot() map[string]int {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return maps.Clone(p.counts)
}

func registerRenderProbe(t *testing.T, server *piko.SSRServer, srcDir string) *renderProbe {
	t.Helper()
	probe := &renderProbe{counts: map[string]int{}}
	server.WithSymbols(templater_domain.SymbolExports{
		readModuleName(t, srcDir) + "/pkg/probe": {
			"Count": reflect.ValueOf(probe.count),
		},
	})
	return probe
}

func assertCookieNames(t *testing.T, want []string, response *http.Response) {
	t.Helper()
	var names []string
	for _, cookie := range response.Cookies() {
		if cookie.Name != csrfCookieName {
			names = append(names, cookie.Name)
		}
	}
	assert.Equal(t, want, names, "Set-Cookie headers")
}

const (
	requestTimeout           = 60 * time.Second
	concurrentRequestTimeout = 60 * time.Second
	csrfCookieName           = "_piko_csrf_token"
)

func serveWithin(t *testing.T, handler http.Handler, url string, timeout time.Duration) *http.Response {
	t.Helper()
	done := make(chan *http.Response, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), "GET", url, nil))
		done <- recorder.Result()
	}()
	select {
	case response := <-done:
		return response
	case <-time.After(timeout):
		t.Fatalf("request for %s did not finish within %s", url, timeout)
		return nil
	}
}

type crossPackageIdentity struct {
	ID   uuid.UUID
	Name string
}

type crossPackageSession struct {
	Name      string
	ExpiresAt time.Time
}

func setupServer(t *testing.T, tc testCase, spec TemplaterTestSpec, options ...piko.Option) (*piko.SSRServer, string, func()) {
	t.Helper()

	absTestCasePath, err := filepath.Abs(tc.Path)
	require.NoError(t, err)

	srcDir := filepath.Join(absTestCasePath, "src")
	absSrcDir, err := filepath.Abs(srcDir)
	require.NoError(t, err)

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	err = os.Chdir(absSrcDir)
	require.NoError(t, err)

	cleanup := func() {
		_ = os.Chdir(originalWd)
	}

	server := piko.New(append([]piko.Option{
		piko.WithCSSReset(piko.WithCSSResetComplete()),
		piko.WithExperimentalPrerendering(spec.ExperimentalPrerender),
	}, options...)...)
	server.WithInterpreterProvider(interp_provider_pipit.NewProvider())

	if spec.RegisteredPackages {
		moduleName := readModuleName(t, absSrcDir)
		server.WithSymbols(templater_domain.SymbolExports{
			moduleName + "/pkg/registered": {
				"GetName": reflect.ValueOf(func() string { return "Registered Package" }),
			},
		})
	}

	if spec.CrossPackageNamedType {
		moduleName := readModuleName(t, absSrcDir)
		server.WithSymbols(templater_domain.SymbolExports{
			"github.com/google/uuid": {
				"UUID":      reflect.ValueOf((*uuid.UUID)(nil)),
				"New":       reflect.ValueOf(uuid.New),
				"MustParse": reflect.ValueOf(uuid.MustParse),
			},
			moduleName + "/pkg/identity": {
				"Identity": reflect.ValueOf((*crossPackageIdentity)(nil)),
				"NewIdentity": reflect.ValueOf(func(name string) crossPackageIdentity {
					return crossPackageIdentity{
						ID:   uuid.MustParse("550e8400-e29b-41d4-a716-446655440000"),
						Name: name,
					}
				}),
			},
		})
	}

	if spec.CrossPackageTimeField {
		moduleName := readModuleName(t, absSrcDir)
		server.WithSymbols(templater_domain.SymbolExports{
			moduleName + "/pkg/session": {
				"Session": reflect.ValueOf((*crossPackageSession)(nil)),
				"NewSession": reflect.ValueOf(func() crossPackageSession {
					return crossPackageSession{
						Name:      "test-session",
						ExpiresAt: time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
					}
				}),
			},
		})
	}

	if spec.DeclaredPackageNames {
		moduleName := readModuleName(t, absSrcDir)
		server.WithSymbols(templater_domain.SymbolExports{
			moduleName + "/pkg/go-labels": {
				"Title": reflect.ValueOf(func() string { return "registered labels" }),
			},
			moduleName + "/pkg/widget/v2": {
				"Name": reflect.ValueOf(func() string { return "registered widget" }),
			},
			moduleName + "/pkg/declared": {
				pipit.PackageNameSymbol: reflect.ValueOf("naming"),
				"Label":                 reflect.ValueOf(func() string { return "registered naming" }),
			},
		})
	}

	server.Configure(piko.PublicConfig{
		BaseDir:        ".",
		PagesSourceDir: "pages",
	})

	return server, absTestCasePath, cleanup
}

func readModuleName(t *testing.T, srcDir string) string {
	t.Helper()
	goModBytes, err := os.ReadFile(filepath.Join(srcDir, "go.mod"))
	require.NoError(t, err, "Failed to read go.mod for module name")
	for line := range bytes.SplitSeq(goModBytes, []byte("\n")) {
		if after, ok := bytes.CutPrefix(line, []byte("module ")); ok {
			return string(bytes.TrimSpace(after))
		}
	}
	t.Fatal("go.mod missing module directive")
	return ""
}

func runTestCase(t *testing.T, tc testCase, options ...piko.Option) {
	resetGlobalStateForTestIsolation()

	spec := loadTestSpec(t, tc)
	server, absTestCasePath, cleanup := setupServer(t, tc, spec, options...)
	defer cleanup()
	defer server.Close()

	var probe *renderProbe
	if len(spec.ExpectedRenderCounts) > 0 {
		probe = registerRenderProbe(t, server, filepath.Join(absTestCasePath, "src"))
	}

	err := server.Generate(t.Context(), piko.RunModeDevInterpreted)

	if spec.ShouldGenerateError {
		require.Error(t, err, "Expected generation to fail for: %s", tc.Name)
		if spec.ErrorContains != "" {
			assert.Contains(t, err.Error(), spec.ErrorContains)
		}
		for _, fragment := range spec.ErrorContainsAll {
			assert.Contains(t, err.Error(), fragment)
		}
		return
	}

	require.NoError(t, err, "Failed to generate project in dev-i mode")

	handler := server.GetHandler()
	require.NotNil(t, handler, "GetHandler returned nil - daemon not built correctly")

	if probe != nil {
		probe.reset()
	}
	response := serveWithin(t, handler, spec.RequestURL, requestTimeout)
	defer func() { _ = response.Body.Close() }()

	if probe != nil {
		assert.Equal(t, spec.ExpectedRenderCounts, probe.snapshot(), "Render calls per request")
	}
	if len(spec.ExpectedCookies) > 0 {
		assertCookieNames(t, spec.ExpectedCookies, response)
	}

	expectedStatus := http.StatusOK
	if spec.ExpectedStatus != 0 {
		expectedStatus = spec.ExpectedStatus
	}

	if spec.ShouldError {
		assert.NotEqual(t, http.StatusOK, response.StatusCode, "Expected error status for: %s", tc.Name)
		return
	}

	assert.Equal(t, expectedStatus, response.StatusCode, "HTTP status code mismatch")

	htmlBytes, readErr := io.ReadAll(response.Body)
	require.NoError(t, readErr, "Failed to read response body")

	goldenPath := filepath.Join(absTestCasePath, "golden", "golden.html")
	assertGoldenFile(t, goldenPath, htmlBytes, "Generated HTML for %s", tc.Name)

	if spec.ConcurrentRequests > 0 {
		assertConcurrentRequestsMatchGolden(t, handler, spec, goldenPath)
	}
}

func assertConcurrentRequestsMatchGolden(t *testing.T, handler http.Handler, spec TemplaterTestSpec, goldenPath string) {
	t.Helper()
	expected, err := os.ReadFile(goldenPath)
	require.NoError(t, err)
	want := string(normaliseHTML(expected))

	bodies := make(chan string, spec.ConcurrentRequests)
	for range spec.ConcurrentRequests {
		go func() {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), "GET", spec.RequestURL, nil))
			bodies <- string(normaliseHTML(recorder.Body.Bytes()))
		}()
	}
	deadline := time.After(concurrentRequestTimeout)
	for index := range spec.ConcurrentRequests {
		select {
		case body := <-bodies:
			assert.Equal(t, want, body, "concurrent response %d of %d", index+1, spec.ConcurrentRequests)
		case <-deadline:
			t.Fatalf("%d of %d concurrent requests did not finish within %s",
				spec.ConcurrentRequests-index, spec.ConcurrentRequests, concurrentRequestTimeout)
		}
	}
}

func loadTestSpec(t *testing.T, tc testCase) TemplaterTestSpec {
	t.Helper()
	var spec TemplaterTestSpec
	specPath := filepath.Join(tc.Path, "testspec.json")
	specBytes, err := os.ReadFile(specPath)
	require.NoError(t, err, "Failed to read testspec.json for %s", tc.Name)

	err = json.Unmarshal(specBytes, &spec)
	require.NoError(t, err, "Failed to parse testspec.json for %s", tc.Name)
	return spec
}

var (
	csrfTokenRegex = regexp.MustCompile(`<meta name="csrf-(token|ephemeral)" content="[^"]*">`)
)

func normaliseHTML(html []byte) []byte {
	normalised := csrfTokenRegex.ReplaceAll(html, []byte(`<meta name="csrf-$1" content="[NORMALIZED]">`))
	return []byte(daemon_frontend.StripRuntimeVersion(string(normalised)))
}

func assertGoldenFile(t *testing.T, goldenPath string, actualBytes []byte, msgAndArgs ...any) {
	t.Helper()

	normalisedActual := normaliseHTML(actualBytes)

	if *updateGoldenFiles {
		require.NoError(t, os.MkdirAll(filepath.Dir(goldenPath), 0755))
		require.NoError(t, os.WriteFile(goldenPath, normalisedActual, 0644))
	}
	expectedBytes, readErr := os.ReadFile(goldenPath)
	require.NoError(t, readErr, "Failed to read golden file %s. Run with -update flag to create it.", goldenPath)

	normalisedExpected := normaliseHTML(expectedBytes)

	if !bytes.Equal(normalisedExpected, normalisedActual) {
		t.Logf("--- EXPECTED (%s) ---\n%s\n--- ACTUAL (%s) ---\n%s\n", filepath.Base(goldenPath), string(normalisedExpected), filepath.Base(goldenPath), string(normalisedActual))
		t.Log(describeFirstDifference(normalisedExpected, normalisedActual))
		assert.Fail(t, fmt.Sprintf("Golden file mismatch: %s. Run with -update if this change is intentional.", goldenPath), msgAndArgs...)
	}
}

func resetGlobalStateForTestIsolation() {
	shutdown.Reset()
	logger.ResetLogger()

	config_domain.ResetGlobalFlagCoordinator()
	config_domain.ResetGlobalResolverRegistry()
	config_domain.ResetDotEnvCache()
	config_domain.ResetSecretManager()

	ast_domain.ClearExpressionCache()
	ast_domain.ResetAllPools()

	compiler_domain.ClearIdentifierRegistry()
	compiler_domain.ClearBindingRegistry()
	compiler_domain.ClearLocRefRegistry()

	collection_domain.ResetStaticCollectionRegistry()
	collection_domain.ResetRuntimeProviderRegistry()
	collection_domain.ResetHybridRegistry()

	goastutil.ResetDynamicCaches()
	ast_domain.ClearSelectorCache()
	i18n_domain.ClearExpressionCache()
	generator_helpers.ClearModulePathCaches()
	render_domain.ClearHTMLLinksCache()
	caller.ResetFrameCache()
	logger_domain.ResetCallerCache()
}

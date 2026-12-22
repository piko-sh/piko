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

package cli

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/aot"
)

func TestEnsurePikoProject(t *testing.T) {
	t.Chdir(t.TempDir())

	var stderr bytes.Buffer
	require.NotZero(t, ensurePikoProject(&stderr), "expected an empty dir to be rejected as a non-Piko project")

	makePikoProject(t)
	stderr.Reset()
	require.Zero(t, ensurePikoProject(&stderr), stderr.String())
}

func TestRunGenerate_NotAProject(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	require.Equal(t, 1, RunGenerateWithIO(t.Context(), nil, &stdout, &stderr), "expected exit 1 outside a Piko project")
}

func TestRunGenerate_RunsGeneratorWithMode(t *testing.T) {
	cases := []struct {
		name      string
		wantMode  string
		arguments []string
	}{
		{name: "default mode", arguments: nil, wantMode: "all"},
		{name: "explicit mode", arguments: []string{"manifest"}, wantMode: "manifest"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			var calls [][]string
			stubGoRunner(t, &calls)

			var stdout, stderr bytes.Buffer
			require.Equal(t, 0, RunGenerateWithIO(t.Context(), testCase.arguments, &stdout, &stderr), stderr.String())
			require.Len(t, calls, 1)
			assert.Equal(t, []string{"run", "./cmd/generator", testCase.wantMode}, calls[0])
		})
	}
}

func TestRunGenerate_RejectsBadModeAndExtraArgs(t *testing.T) {
	cases := []struct {
		name      string
		arguments []string
	}{
		{name: "unknown mode", arguments: []string{"bogus"}},
		{name: "extra argument", arguments: []string{"all", "extra"}},
		{name: "unknown flag", arguments: []string{"schemas", "--force"}},
		{name: "accept breaking without schemas", arguments: []string{"manifest", "--accept-breaking"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			var calls [][]string
			stubGoRunner(t, &calls)

			var stdout, stderr bytes.Buffer
			assert.Equal(t, 1, RunGenerateWithIO(t.Context(), testCase.arguments, &stdout, &stderr))
			assert.NotEmpty(t, stderr.String(), "expected a message explaining the rejection")
			assert.Empty(t, calls, "the generator must not run when arguments are rejected")
		})
	}
}

func TestRunGenerate_SchemasMode(t *testing.T) {
	cases := []struct {
		name            string
		arguments       []string
		wantMode        string
		wantEnvironment []string
	}{
		{name: "schemas", arguments: []string{"schemas"}, wantMode: "schemas", wantEnvironment: nil},
		{
			name:            "schemas accepting a break",
			arguments:       []string{"schemas", "--accept-breaking"},
			wantMode:        "schemas",
			wantEnvironment: []string{"PIKO_SCHEMAS_COMPATIBILITY_OVERRIDE=accept-breaking"},
		},
		{
			name:            "flag before the default mode",
			arguments:       []string{"-accept-breaking"},
			wantMode:        "all",
			wantEnvironment: []string{"PIKO_SCHEMAS_COMPATIBILITY_OVERRIDE=accept-breaking"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			var calls [][]string
			var environment []string
			previous := runGoCommand
			runGoCommand = func(_ context.Context, invocation goInvocation) int {
				calls = append(calls, slices.Clone(invocation.arguments))
				environment = invocation.environment
				return 0
			}
			t.Cleanup(func() { runGoCommand = previous })

			var stdout, stderr bytes.Buffer
			require.Equal(t, 0, RunGenerateWithIO(t.Context(), testCase.arguments, &stdout, &stderr), stderr.String())
			require.Len(t, calls, 1)
			assert.Equal(t, []string{"run", "./cmd/generator", testCase.wantMode}, calls[0])
			assert.Equal(t, testCase.wantEnvironment, environment)
		})
	}
}

func TestRunBuild_AcceptBreakingReachesOnlyTheGenerator(t *testing.T) {
	t.Chdir(t.TempDir())
	makePikoProject(t)
	var environments [][]string
	previous := runGoCommand
	runGoCommand = func(_ context.Context, invocation goInvocation) int {
		environments = append(environments, invocation.environment)
		return 0
	}
	t.Cleanup(func() { runGoCommand = previous })

	var stdout, stderr bytes.Buffer
	require.Equal(t, 0, RunBuildWithIO(t.Context(), []string{"--accept-breaking"}, &stdout, &stderr), stderr.String())
	require.Len(t, environments, 2)
	assert.Equal(t, []string{"PIKO_SCHEMAS_COMPATIBILITY_OVERRIDE=accept-breaking"}, environments[0])
	assert.Nil(t, environments[1])
}

func TestRunBuild_AcceptBreakingModeValidation(t *testing.T) {
	cases := []struct {
		name      string
		arguments []string
		wantCode  int
	}{
		{name: "schemas mode allows accept-breaking", arguments: []string{"--mode", "schemas", "--accept-breaking"}, wantCode: 0},
		{name: "manifest mode rejects accept-breaking", arguments: []string{"--mode", "manifest", "--accept-breaking"}, wantCode: 1},
		{name: "assets mode rejects accept-breaking", arguments: []string{"--mode", "assets", "--accept-breaking"}, wantCode: 1},
		{name: "sql mode rejects accept-breaking", arguments: []string{"--mode", "sql", "--accept-breaking"}, wantCode: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			var calls [][]string
			stubGoRunner(t, &calls)

			var stdout, stderr bytes.Buffer
			code := RunBuildWithIO(t.Context(), testCase.arguments, &stdout, &stderr)
			assert.Equal(t, testCase.wantCode, code, "stderr: %s", stderr.String())
			if testCase.wantCode != 0 {
				assert.Contains(t, stderr.String(), "--accept-breaking")
				assert.Empty(t, calls, "build must not run when --accept-breaking is rejected for the mode")
			} else {
				assert.Len(t, calls, 2)
			}
		})
	}
}

func TestRunBuild_UnknownArg(t *testing.T) {
	t.Chdir(t.TempDir())
	makePikoProject(t)

	var stdout, stderr bytes.Buffer
	require.Equal(t, 1, RunBuildWithIO(t.Context(), []string{"--bogus"}, &stdout, &stderr), "expected exit 1 for an unknown argument")
}

func TestRunBuild_FlagParsing(t *testing.T) {
	t.Chdir(t.TempDir())
	makePikoProject(t)

	cases := []struct {
		name      string
		arguments []string
		wantCode  int
	}{
		{name: "equals form output rejected mode", arguments: []string{"--output=bin/x", "--mode=bogus"}, wantCode: 1},
		{name: "unknown mode", arguments: []string{"--mode", "bogus"}, wantCode: 1},
		{name: "dangling output value", arguments: []string{"--output"}, wantCode: 1},
		{name: "unknown flag", arguments: []string{"--bogus"}, wantCode: 1},
		{name: "unknown positional", arguments: []string{"positional"}, wantCode: 1},
		{name: "help exits zero", arguments: []string{"--help"}, wantCode: 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var calls [][]string
			stubGoRunner(t, &calls)

			var stdout, stderr bytes.Buffer
			code := RunBuildWithIO(t.Context(), testCase.arguments, &stdout, &stderr)
			assert.Equal(t, testCase.wantCode, code, "stderr: %s", stderr.String())
			assert.Empty(t, calls, "no case here should reach the go toolchain")
		})
	}
}

func TestRunBuild_HelpGoesToStdout(t *testing.T) {
	t.Chdir(t.TempDir())
	var calls [][]string
	stubGoRunner(t, &calls)

	var stdout, stderr bytes.Buffer
	code := RunBuildWithIO(t.Context(), []string{"--help"}, &stdout, &stderr)
	assert.Equal(t, 0, code, "help must exit zero even outside a Piko project")
	assert.Contains(t, stdout.String(), "Usage: piko build", "help must be written to stdout")
	assert.Empty(t, stderr.String(), "help must not be written to stderr")
	assert.Empty(t, calls, "help must not run the go toolchain")
}

func TestRunBuild_GeneratesThenBuilds(t *testing.T) {
	cases := []struct {
		name      string
		arguments []string
		wantBuild []string
	}{
		{name: "embed by default", arguments: nil, wantBuild: []string{"build", "-tags", "piko_embed", "-o", "bin/app", "./cmd/main"}},
		{name: "no embed omits tag", arguments: []string{"--no-embed"}, wantBuild: []string{"build", "-o", "bin/app", "./cmd/main"}},
		{name: "output shorthand", arguments: []string{"-o", "custom/app"}, wantBuild: []string{"build", "-tags", "piko_embed", "-o", "custom/app", "./cmd/main"}},
		{name: "output long equals", arguments: []string{"--output=custom/app"}, wantBuild: []string{"build", "-tags", "piko_embed", "-o", "custom/app", "./cmd/main"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			var calls [][]string
			stubGoRunner(t, &calls)

			var stdout, stderr bytes.Buffer
			code := RunBuildWithIO(t.Context(), testCase.arguments, &stdout, &stderr)
			require.Equal(t, 0, code, stderr.String())
			require.Len(t, calls, 2, "expected the generator then the build, in that order")
			assert.Equal(t, []string{"run", "./cmd/generator", "all"}, calls[0], "the generator must run first")
			assert.Equal(t, testCase.wantBuild, calls[1], "the build must follow the generator")
		})
	}
}

func TestRunBuild_GeneratorFailureAbortsBuild(t *testing.T) {
	t.Chdir(t.TempDir())
	makePikoProject(t)

	var calls [][]string
	previous := runGoCommand
	runGoCommand = func(_ context.Context, invocation goInvocation) int {
		calls = append(calls, slices.Clone(invocation.arguments))
		return 2
	}
	t.Cleanup(func() { runGoCommand = previous })

	var stdout, stderr bytes.Buffer
	code := RunBuildWithIO(t.Context(), nil, &stdout, &stderr)
	assert.Equal(t, 2, code, "the generator exit code must propagate")
	require.Len(t, calls, 1, "the build must not run after a generator failure")
	assert.Equal(t, []string{"run", "./cmd/generator", "all"}, calls[0])
}

func TestRunDev_RejectsUnknownArguments(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	code := RunDevWithIO(t.Context(), []string{"--anything"}, &stdout, &stderr)
	assert.Equal(t, 1, code, "expected exit 1 for an unknown dev argument")
	assert.NotEmpty(t, stderr.String(), "expected an error message naming the unknown argument")
}

func TestRunDevInterpreted_RejectsUnknownArguments(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	code := RunDevInterpretedWithIO(t.Context(), []string{"--anything"}, &stdout, &stderr)
	assert.Equal(t, 1, code, "expected exit 1 for an unknown dev-i argument")
	assert.Contains(t, stderr.String(), "piko dev-i", "expected the error message to name the dev-i command")
}

func TestRunDev_GeneratesThenRuns(t *testing.T) {
	cases := []struct {
		name     string
		run      func(context.Context, []string, io.Writer, io.Writer) int
		wantMode string
	}{
		{name: "dev", run: RunDevWithIO, wantMode: "dev"},
		{name: "dev-i", run: RunDevInterpretedWithIO, wantMode: "dev-i"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			var calls [][]string
			stubGoRunner(t, &calls)

			var stdout, stderr bytes.Buffer
			code := testCase.run(t.Context(), nil, &stdout, &stderr)
			require.Equal(t, 0, code, stderr.String())
			require.Len(t, calls, 2, "expected the generator then the dev server")
			assert.Equal(t, []string{"run", "./cmd/generator", "all"}, calls[0])
			assert.Equal(t, []string{"run", "./cmd/main", testCase.wantMode}, calls[1])
		})
	}
}

func TestRunDev_GenerateStepOnlyWarnsAboutBreakingSchemas(t *testing.T) {
	cases := []struct {
		name            string
		wantEnvironment []string
		setEnvironment  bool
	}{
		{name: "warn by default", wantEnvironment: []string{"PIKO_SCHEMAS_COMPATIBILITY=warn"}},
		{name: "the user's setting wins", setEnvironment: true, wantEnvironment: nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			makePikoProject(t)
			if testCase.setEnvironment {
				t.Setenv(schemasCompatibilityEnvironment, "enforce")
			}
			var environments [][]string
			previous := runGoCommand
			runGoCommand = func(_ context.Context, invocation goInvocation) int {
				environments = append(environments, invocation.environment)
				return 0
			}
			t.Cleanup(func() { runGoCommand = previous })

			var stdout, stderr bytes.Buffer
			require.Equal(t, 0, RunDevWithIO(t.Context(), nil, &stdout, &stderr), stderr.String())
			require.Len(t, environments, 2)
			assert.Equal(t, testCase.wantEnvironment, environments[0])
			assert.Nil(t, environments[1], "the dev server itself gets no extra environment")
		})
	}
}

func makePikoProject(t *testing.T) {
	t.Helper()
	for _, directory := range requiredProjectDirs {
		require.NoError(t, os.MkdirAll(directory, 0o755))
	}
}

func stubGoRunner(t *testing.T, calls *[][]string) {
	t.Helper()
	previous := runGoCommand
	runGoCommand = func(_ context.Context, invocation goInvocation) int {
		*calls = append(*calls, slices.Clone(invocation.arguments))
		return 0
	}
	t.Cleanup(func() { runGoCommand = previous })
}

func TestRunGo_ReportsTheChildExitCode(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go toolchain is not available")
	}
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := runGo(t.Context(), goInvocation{
		stdout:      &stdout,
		stderr:      &stderr,
		arguments:   []string{"env", "GONOSUMDB"},
		environment: []string{"GONOSUMDB=example.invalid"},
	})
	require.Equal(t, 0, code, stderr.String())
	assert.Equal(t, "example.invalid\n", stdout.String(), "the extra environment reaches the toolchain")

	stdout.Reset()
	stderr.Reset()
	code = runGo(t.Context(), goInvocation{stdout: &stdout, stderr: &stderr, arguments: []string{"no-such-command"}, environment: nil})
	assert.NotZero(t, code)
	assert.Contains(t, stderr.String(), "`go no-such-command` failed")
}

// TestRunBuild_NativeAOTUsesTheServerRelease exercises the real Go toolchain.
// go run omits the automatic VCS stamp even when go build records it.
func TestRunBuild_NativeAOTUsesTheServerRelease(t *testing.T) {
	generator, err := os.ReadFile("testdata/build-stamp/generator.go")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, goflags string
		repository    bool
	}{
		{name: "git revision", repository: true},
		{name: "VCS disabled", goflags: "-buildvcs=false", repository: true},
		{name: "source archive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("GOWORK", "off")
			t.Setenv("GOENV", "off")
			t.Setenv("GOFLAGS", tc.goflags)
			t.Setenv(aot.EnvRequest, "0")
			makePikoProject(t)
			require.NoError(t, os.WriteFile("go.mod", []byte("module fixture.example/buildstamp\n\ngo 1.24\n"), 0o600))
			require.NoError(t, os.WriteFile("cmd/generator/main.go", generator, 0o600))
			require.NoError(t, os.WriteFile("cmd/main/main.go", []byte("package main\nfunc main() {}\n"), 0o600))

			want := "unversioned"
			if tc.repository {
				if _, err := exec.LookPath("git"); err != nil {
					t.Skip("Git unavailable")
				}
				git := func(args ...string) string {
					t.Helper()
					cmd := exec.CommandContext(t.Context(), "git", args...)
					out, err := cmd.CombinedOutput()
					require.NoError(t, err, "%s", out)
					return strings.TrimSpace(string(out))
				}
				git("init", "-q")
				git("add", ".")
				git("-c", "user.name=Build Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
				if tc.goflags == "" {
					want = git("rev-parse", "HEAD")
				}
			}
			var stdout, stderr bytes.Buffer
			code := RunBuildWithIO(t.Context(), []string{"--native-aot", "-o", "server.exe"}, &stdout, &stderr)
			require.Zero(t, code, stderr.String())
			manifestRelease := func() string {
				t.Helper()
				file, err := os.Open("dist/aot/manifest.json")
				require.NoError(t, err)
				defer func() { require.NoError(t, file.Close()) }()
				manifest, err := aot.Decode(file, aot.Limits{})
				require.NoError(t, err)
				return manifest.Build.Release
			}
			gotManifest := manifestRelease()
			assert.Equal(t, want, gotManifest)
			info, err := buildinfo.ReadFile("server.exe")
			require.NoError(t, err)
			got := "unversioned"
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					got = setting.Value
				}
			}
			assert.Equal(t, gotManifest, got)
			if tc.repository && tc.goflags == "" {
				t.Setenv(aot.EnvRequest, "1")
				require.NoError(t, os.Remove("dist/aot/manifest.json"))
				require.Zero(t, RunGenerateWithIO(t.Context(), nil, &stdout, &stderr), stderr.String())
				assert.Equal(t, want, manifestRelease())
			}
		})
	}
}

func TestRunBuild_NativeAOTMissingManifestAbortsBuild(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GOWORK", "off")
	makePikoProject(t)
	require.NoError(t, os.WriteFile("go.mod", []byte("module fixture.example/missing\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.WriteFile("cmd/generator/main.go", []byte("package main\nfunc main() {}\n"), 0o600))
	var stdout, stderr bytes.Buffer
	code := RunBuildWithIO(t.Context(), []string{"--native-aot"}, &stdout, &stderr)
	require.NotZero(t, code)
	assert.Contains(t, stderr.String(), "aotgen.Option()")
	assert.NoFileExists(t, filepath.Join("bin", "app"))
}

func TestRunBuild_NativeAOTNeedsModeAll(t *testing.T) {
	t.Chdir(t.TempDir())
	makePikoProject(t)
	var calls [][]string
	stubGoRunner(t, &calls)

	var stdout, stderr bytes.Buffer
	code := RunBuildWithIO(t.Context(), []string{"--native-aot", "--mode", "assets"}, &stdout, &stderr)

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "--mode all")
	assert.Empty(t, calls)
}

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
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/json"
	"piko.sh/periwinkle"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

const (
	unrelatedSchema   = "package ledger\n\nschema ledger\n\n@root\ntype Entry record {\n\tID uint64\n}\n"
	unrelatedSchemaV2 = "package ledger\n\nschema ledger\n\n@root\ntype Entry record {\n\tID    uint64\n\tTitle string\n}\n"
	multiRootSchema   = "package events\n\nschema events\n\n@root\ntype Signup record {\n\tID uint64\n}\n\n" +
		"@root\ntype Login record {\n\tName string\n}\n"
)

func newTestInspector() *schemaInspector {
	return &schemaInspector{newSandbox: safedisk.NewSandbox, schemasDirectory: schemagen_dto.DefaultSchemasDirectory}
}

func writeTestFile(t *testing.T, path string, content []byte) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, content, 0o600))
	return path
}

func writeManifestImports(t *testing.T, importRoot string) {
	t.Helper()
	imports, err := pagecontract_schema.Imports()
	require.NoError(t, err)
	for importPath, text := range imports {
		writeTestFile(t, filepath.Join(importRoot, filepath.FromSlash(importPath)), []byte(text))
	}
}

func writeManifestSchema(t *testing.T, path string) string {
	t.Helper()
	writeManifestImports(t, filepath.Dir(path))
	return writeTestFile(t, path, []byte(pagecontract_schema.Source()))
}

func parseTestSchema(t *testing.T, source string) *periwinkle.Schema {
	t.Helper()
	parsed, err := periwinkle.ParseNamed("test.pwk", []byte(source))
	require.NoError(t, err)
	return parsed
}

func requireInspectEnvelope(t *testing.T, output []byte) {
	t.Helper()
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(output, &envelope))
	assert.Contains(t, string(output), "/inspect-route")
}

func TestSchemaInspectorSchemaFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	schemaPath := writeManifestSchema(t, filepath.Join(directory, "manifest.pwk"))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))

	output, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{schemaPath: schemaPath, framePath: framePath})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)
}

func TestSchemaInspectorPackageDirectoryMapsToSchemaFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	writeManifestSchema(t, filepath.Join(directory, "manifest.pwk"))
	writeTestFile(t, filepath.Join(directory, "manifest", "manifest_pwk.go"), []byte("package manifest\n"))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))

	output, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{
		schemaPath: filepath.Join(directory, "manifest"),
		framePath:  framePath,
	})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)
}

func TestSchemaInspectorDirectoryWithOneSchema(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	writeManifestSchema(t, filepath.Join(directory, "pages", "manifest.pwk"))
	writeTestFile(t, filepath.Join(directory, "pages", ".periwinkle-snapshot.pwk"), []byte("broken"))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))

	output, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{
		schemaPath: filepath.Join(directory, "pages"),
		framePath:  framePath,
	})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)
}

func TestSchemaInspectorLineagePicksTheMatchingRevision(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	writeTestFile(t, filepath.Join(directory, "lineage", "v1_old.pwk"), []byte(unrelatedSchema))
	writeManifestSchema(t, filepath.Join(directory, "lineage", "v2_current.pwk"))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))

	output, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{
		schemaPath: filepath.Join(directory, "lineage"),
		framePath:  framePath,
		root:       "Manifest",
	})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)
}

func TestSchemaInspectorSalt(t *testing.T) {
	t.Parallel()

	salt := []byte("tenant-key")
	directory := t.TempDir()
	schemaPath := writeManifestSchema(t, filepath.Join(directory, "manifest.pwk"))
	frame, err := manifest_pwk.EncodeManifest(nil, &manifest_pwk.Manifest{
		Pages: map[string]manifest_pwk.ManifestPageEntry{
			"pages/index.pk": {RoutePatterns: map[string]string{"en": "/inspect-route"}},
		},
	}, wire.WithFingerprintSalt(salt))
	require.NoError(t, err)
	framePath := writeTestFile(t, filepath.Join(directory, "salted.bin"), frame)

	output, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{schemaPath: schemaPath, framePath: framePath, salt: salt})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)

	_, err = newTestInspector().inspect(t.Context(), schemaInspectRequest{schemaPath: schemaPath, framePath: framePath})
	require.ErrorIs(t, err, errSchemaInspectNoRevision)
}

func TestSchemaInspectorErrors(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	manifestPath := writeManifestSchema(t, filepath.Join(directory, "manifest.pwk"))
	unrelatedPath := writeTestFile(t, filepath.Join(directory, "ledger.pwk"), []byte(unrelatedSchema))
	brokenPath := writeTestFile(t, filepath.Join(directory, "broken.pwk"), []byte("package broken\n\nschema {"))
	importPath := writeTestFile(t, filepath.Join(directory, "imports.pwk"),
		[]byte("package imports\n\nschema imports\n\nimport \"other.pwk\"\n\n@root\ntype Entry record {\n\tID uint64\n}\n"))
	textPath := writeTestFile(t, filepath.Join(directory, "notes.txt"), []byte("notes"))
	writeTestFile(t, filepath.Join(directory, "mixed", "a.pwk"), []byte(unrelatedSchema))
	writeTestFile(t, filepath.Join(directory, "mixed", "b.pwk"), []byte(unrelatedSchema))
	require.NoError(t, os.MkdirAll(filepath.Join(directory, "empty"), 0o750))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))
	shortPath := writeTestFile(t, filepath.Join(directory, "short.bin"), []byte("PWK"))

	testCases := []struct {
		wantErr error
		name    string
		request schemaInspectRequest
	}{
		{name: "schema missing", request: schemaInspectRequest{schemaPath: filepath.Join(directory, "missing.pwk"), framePath: framePath}},
		{name: "not a schema", request: schemaInspectRequest{schemaPath: textPath, framePath: framePath}, wantErr: errSchemaInspectPath},
		{name: "broken schema", request: schemaInspectRequest{schemaPath: brokenPath, framePath: framePath}, wantErr: errSchemaInspectInvalidSchema},
		{name: "schema imports", request: schemaInspectRequest{schemaPath: importPath, framePath: framePath}, wantErr: errSchemaInspectInvalidSchema},
		{name: "unrelated directory", request: schemaInspectRequest{schemaPath: filepath.Join(directory, "mixed"), framePath: framePath}, wantErr: errSchemaInspectAmbiguousDirectory},
		{name: "empty directory", request: schemaInspectRequest{schemaPath: filepath.Join(directory, "empty"), framePath: framePath}, wantErr: errSchemaInspectNoSchema},
		{name: "frame missing", request: schemaInspectRequest{schemaPath: manifestPath, framePath: filepath.Join(directory, "missing.bin")}},
		{name: "frame header", request: schemaInspectRequest{schemaPath: manifestPath, framePath: shortPath}},
		{name: "other schema", request: schemaInspectRequest{schemaPath: unrelatedPath, framePath: framePath}, wantErr: errSchemaInspectNoRevision},
		{name: "unknown root", request: schemaInspectRequest{schemaPath: manifestPath, framePath: framePath, root: "Order"}, wantErr: errSchemaInspectUnknownRoot},
		{name: "frame too large", request: schemaInspectRequest{schemaPath: manifestPath, framePath: framePath, limits: schemaLimits{frameBytes: 8}}},
		{name: "json too large", request: schemaInspectRequest{schemaPath: manifestPath, framePath: framePath, limits: schemaLimits{jsonBytes: 8}}, wantErr: wire.ErrLimitExceeded},
		{name: "verify limit", request: schemaInspectRequest{schemaPath: manifestPath, framePath: framePath, limits: schemaLimits{verify: map[string]uint64{"strings": 1}}}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			output, err := newTestInspector().inspect(t.Context(), testCase.request)
			require.Error(t, err)
			assert.Nil(t, output)
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
			}
		})
	}
}

func manifestWithImport(importPath string) []byte {
	source := pagecontract_schema.Source()
	return []byte(strings.Replace(source, "\nschema manifest\n", "\nschema manifest\n\nimport \""+importPath+"\"\n", 1))
}

func TestSchemaInspectorResolvesImportsInTheProjectSchemasDirectory(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	writeTestFile(t, filepath.Join(project, "go.mod"), []byte("module example.com/shop\n"))
	writeTestFile(t, filepath.Join(project, "schemas", "_shared", "extra.pwk"), []byte("package extra\n\nschema extra\n\ntype Extra struct {\n\tID uint64\n}\n"))
	writeManifestImports(t, filepath.Join(project, "schemas"))
	schemaPath := writeTestFile(t, filepath.Join(project, "schemas", "pages", "manifest.pwk"), manifestWithImport("_shared/extra.pwk"))
	framePath := writeTestFile(t, filepath.Join(project, "manifest.bin"), buildTestManifestFile(t))

	output, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{schemaPath: schemaPath, framePath: framePath})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)

	outside := writeTestFile(t, filepath.Join(project, "elsewhere", "manifest.pwk"), manifestWithImport("_shared/extra.pwk"))
	_, err = newTestInspector().inspect(t.Context(), schemaInspectRequest{schemaPath: outside, framePath: framePath})
	require.ErrorIs(t, err, errSchemaInspectInvalidSchema)

	output, err = newTestInspector().inspect(t.Context(), schemaInspectRequest{
		schemaPath: outside,
		framePath:  framePath,
		importRoot: filepath.Join(project, "schemas"),
	})
	require.NoError(t, err)
	requireInspectEnvelope(t, output)

	_, err = newTestInspector().inspect(t.Context(), schemaInspectRequest{
		schemaPath: outside,
		framePath:  framePath,
		importRoot: filepath.Join(project, "missing"),
	})
	require.Error(t, err)
}

func TestSchemaInspectorRefusesImportsThroughLinks(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	writeTestFile(t, filepath.Join(project, "go.mod"), []byte("module example.com/shop\n"))
	target := writeTestFile(t, filepath.Join(project, "outside", "extra.pwk"), []byte("package extra\n\nschema extra\n\ntype Extra struct {\n\tID uint64\n}\n"))
	require.NoError(t, os.MkdirAll(filepath.Join(project, "schemas", "_shared"), 0o750))
	require.NoError(t, os.Symlink(target, filepath.Join(project, "schemas", "_shared", "extra.pwk")))
	writeManifestImports(t, filepath.Join(project, "schemas"))
	schemaPath := writeTestFile(t, filepath.Join(project, "schemas", "manifest.pwk"), manifestWithImport("_shared/extra.pwk"))
	framePath := writeTestFile(t, filepath.Join(project, "manifest.bin"), buildTestManifestFile(t))

	_, err := newTestInspector().inspect(t.Context(), schemaInspectRequest{schemaPath: schemaPath, framePath: framePath})
	require.ErrorIs(t, err, errSchemaInspectInvalidSchema)
}

func TestSchemaInspectorStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	schemaPath := writeManifestSchema(t, filepath.Join(directory, "manifest.pwk"))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))
	cause := errors.New("stopped by the test")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	_, err := newTestInspector().inspect(ctx, schemaInspectRequest{schemaPath: schemaPath, framePath: framePath})
	require.ErrorIs(t, err, cause)
}

func TestSchemaInspectorTooManySchemaFiles(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "lineage")
	for version := range schemagen_dto.DefaultMaxRevisions + 1 {
		writeTestFile(t, filepath.Join(directory, "v"+strconv.Itoa(version+1)+".pwk"), nil)
	}
	_, err := newTestInspector().listSchemaFiles(directory)
	require.ErrorIs(t, err, errSchemaInspectTooManyRevisions)
}

func TestSelectRevision(t *testing.T) {
	t.Parallel()

	first := schemaRevision{schema: parseTestSchema(t, unrelatedSchema), file: "v1.pwk", version: 1}
	second := schemaRevision{schema: parseTestSchema(t, unrelatedSchemaV2), file: "v2.pwk", version: 2}
	revisions := []schemaRevision{first, second}
	firstIdentity, err := first.schema.Identity(nil)
	require.NoError(t, err)
	secondIdentity, err := second.schema.Identity(nil)
	require.NoError(t, err)

	t.Run("exact fingerprint wins", func(t *testing.T) {
		t.Parallel()
		header := wire.Header{SchemaCompatibilityID: firstIdentity.CompatibilityID, SchemaFingerprint: firstIdentity.Fingerprint}
		selected, err := selectRevision(revisions, &header, nil)
		require.NoError(t, err)
		expected := "v2.pwk"
		if firstIdentity.CompatibilityID != secondIdentity.CompatibilityID || firstIdentity.Fingerprint != secondIdentity.Fingerprint {
			expected = "v1.pwk"
		}
		assert.Equal(t, expected, selected.file)
	})
	t.Run("newest compatible revision for short headers", func(t *testing.T) {
		t.Parallel()
		header := wire.Header{SchemaCompatibilityID: secondIdentity.CompatibilityID, Flags: wire.FlagShortHeader}
		selected, err := selectRevision(revisions, &header, nil)
		require.NoError(t, err)
		assert.Equal(t, "v2.pwk", selected.file)
	})
	t.Run("no match", func(t *testing.T) {
		t.Parallel()
		header := wire.Header{SchemaCompatibilityID: 1}
		_, err := selectRevision(revisions, &header, nil)
		require.ErrorIs(t, err, errSchemaInspectNoRevision)
		assert.Contains(t, err.Error(), "v1.pwk, v2.pwk")
	})
	t.Run("salt too long", func(t *testing.T) {
		t.Parallel()
		header := wire.Header{SchemaCompatibilityID: 1}
		_, err := selectRevision(revisions, &header, make([]byte, periwinkle.MaxInspectSaltBytes+1))
		require.ErrorIs(t, err, periwinkle.ErrInspectSaltTooLong)
	})
}

func TestCheckFrameRoot(t *testing.T) {
	t.Parallel()

	parsed := parseTestSchema(t, multiRootSchema)
	roots := rootSectionsOf(parsed)
	require.Len(t, roots, 2)
	signup := wire.Header{RootSectionID: roots["Signup"]}

	require.NoError(t, checkFrameRoot(parsed, &signup, ""))
	require.NoError(t, checkFrameRoot(parsed, &signup, "Signup"))
	require.ErrorIs(t, checkFrameRoot(parsed, &signup, "Login"), errSchemaInspectRootMismatch)
	require.ErrorIs(t, checkFrameRoot(parsed, &signup, "Order"), errSchemaInspectUnknownRoot)

	unknown := wire.Header{RootSectionID: 999}
	err := checkFrameRoot(parsed, &unknown, "")
	require.ErrorIs(t, err, errSchemaInspectFrameRoot)
	assert.Contains(t, err.Error(), "Login, Signup")
}

func TestParseRevisionFilename(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		wantVersion uint32
		wantOK      bool
	}{
		{name: "v1.pwk", wantVersion: 1, wantOK: true},
		{name: "v12_add-title.pwk", wantVersion: 12, wantOK: true},
		{name: "v4294967295.pwk", wantVersion: 4294967295, wantOK: true},
		{name: "v4294967296.pwk"},
		{name: "v0.pwk"},
		{name: "v01.pwk"},
		{name: "v.pwk"},
		{name: "v1_.pwk"},
		{name: "v1_bad label.pwk"},
		{name: "order.pwk"},
		{name: "v1.txt"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			version, ok := parseRevisionFilename(testCase.name)
			assert.Equal(t, testCase.wantOK, ok)
			assert.Equal(t, testCase.wantVersion, version)
		})
	}
}

func TestRunInspectSchemaFlags(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		wantStderr string
		arguments  []string
	}{
		{name: "root needs schema", arguments: []string{"--root", "Order", "frame.bin"}, wantStderr: "--root, --salt, --limit, --import-root and --timeout are only valid with --schema"},
		{name: "salt needs schema", arguments: []string{"--salt", "0aff", "frame.bin"}, wantStderr: "--root, --salt, --limit, --import-root and --timeout are only valid with --schema"},
		{name: "timeout needs schema", arguments: []string{"--timeout=1s", "frame.bin"}, wantStderr: "--root, --salt, --limit, --import-root and --timeout are only valid with --schema"},
		{name: "import root needs schema", arguments: []string{"--import-root", "schemas", "frame.bin"}, wantStderr: "only valid with --schema"},
		{name: "limit needs schema", arguments: []string{"--limit", "strings=5", "frame.bin"}, wantStderr: "only valid with --schema"},
		{name: "wal flags", arguments: []string{"--schema", "schemas/order.pwk", "--effective", "frame.bin"}, wantStderr: "not valid with --schema"},
		{name: "frame missing", arguments: []string{"--schema", "schemas/order.pwk"}, wantStderr: "exactly one frame file"},
		{name: "value missing", arguments: []string{"frame.bin", "--schema"}, wantStderr: "--schema needs a value"},
		{name: "empty value", arguments: []string{"--schema=", "frame.bin"}, wantStderr: "the value is empty"},
		{name: "bad root", arguments: []string{"--schema", "s.pwk", "--root", "not-a-name", "frame.bin"}, wantStderr: "is not a record name"},
		{name: "bad timeout", arguments: []string{"--schema", "s.pwk", "--timeout", "soon", "frame.bin"}, wantStderr: "Invalid --timeout"},
		{name: "timeout too long", arguments: []string{"--schema", "s.pwk", "--timeout", "2h", "frame.bin"}, wantStderr: "is not between"},
		{name: "schema not found", arguments: []string{"--schema", filepath.Join(t.TempDir(), "missing.pwk"), "frame.bin"}, wantStderr: "Error inspecting frame.bin"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			exitCode := RunInspectWithIO(t.Context(), testCase.arguments, &stdout, &stderr)
			assert.Equal(t, 1, exitCode)
			assert.Contains(t, stderr.String(), testCase.wantStderr)
			assert.Empty(t, stdout.String())
		})
	}
}

func TestRunInspectSchemaPrintsJSON(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	schemaPath := writeManifestSchema(t, filepath.Join(directory, "manifest.pwk"))
	framePath := writeTestFile(t, filepath.Join(directory, "manifest.bin"), buildTestManifestFile(t))

	var stdout, stderr bytes.Buffer
	exitCode := RunInspectWithIO(t.Context(), []string{
		"--schema", schemaPath, "--root", "Manifest", "--limit", "slice-length=1000", "--timeout", "1m", "--compact", framePath,
	}, &stdout, &stderr)
	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "/inspect-route")
	assert.Empty(t, stderr.String())
}

func TestInspectSaltFlagValidation(t *testing.T) {
	t.Parallel()

	var flags inspectFlags
	require.NoError(t, setInspectValueFlag(&flags, inspectFlagSalt, "0aff"))
	assert.Equal(t, []byte{0x0a, 0xff}, flags.salt)

	require.ErrorIs(t, setInspectValueFlag(&flags, inspectFlagSalt, "not-hex"), errInspectInvalidSalt)
	require.ErrorIs(t, setInspectValueFlag(&flags, inspectFlagSalt, strings.Repeat("ab", periwinkle.MaxInspectSaltBytes+1)), errInspectSaltTooLong)
	require.ErrorIs(t, setInspectValueFlag(&flags, inspectFlagSalt, " "), errInspectEmptyValue)
}

func TestInspectValueFlagSentinels(t *testing.T) {
	t.Parallel()

	var flags inspectFlags
	require.ErrorIs(t, setInspectValueFlag(&flags, inspectFlagRoot, "not-a-name"), errInspectInvalidRoot)
	require.ErrorIs(t, setInspectValueFlag(&flags, inspectFlagTimeout, "2h"), errInspectTimeoutRange)
	require.Error(t, setInspectValueFlag(&flags, inspectFlagTimeout, "soon"))
	require.ErrorIs(t, setInspectValueFlag(&flags, inspectFlagLimit, "colour=1"), errInspectInvalidLimit)
	require.NoError(t, setInspectValueFlag(&flags, inspectFlagLimit, "strings=5"))
	assert.True(t, usesSchemaFlags(&flags))

	var importFlags inspectFlags
	require.NoError(t, setInspectValueFlag(&importFlags, inspectFlagImportRoot, "schemas"))
	assert.Equal(t, "schemas", importFlags.importRoot)
	assert.True(t, usesSchemaFlags(&importFlags))
}

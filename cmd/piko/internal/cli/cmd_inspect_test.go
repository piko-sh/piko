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
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
	"piko.sh/piko/internal/persistence"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
	"piko.sh/piko/internal/storage/storage_schema"
	"pipit.sh/pipit"
)

func TestRunInspect_MissingArgs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		arguments []string
	}{
		{name: "no arguments", arguments: nil},
		{name: "type only", arguments: []string{"manifest"}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := RunInspectWithIO(t.Context(), tc.arguments, &stdout, &stderr)
			assert.Equal(t, 1, code, "exit code = %d, want 1", code)
			assert.Contains(t, stderr.String(), "piko inspect", "stderr should contain usage text, got: %s", stderr.String())
		})
	}
}

func TestRunInspect_UnknownType(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"nonexistent", "file.bin"}, &stdout, &stderr)
	assert.Equal(t, 1, code, "exit code = %d, want 1", code)
	assert.Contains(t, stderr.String(), "Unknown type", "stderr should mention unknown type, got: %s", stderr.String())
	assert.Contains(t, stderr.String(), "nonexistent", "stderr should include the type name, got: %s", stderr.String())
}

func TestRunInspect_UnknownFlag(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"wal", "file.wal", "--bogus"}, &stdout, &stderr)
	assert.Equal(t, 1, code, "exit code = %d, want 1", code)
	assert.Contains(t, stderr.String(), "--bogus", "stderr should mention the unknown flag, got: %s", stderr.String())
}

func TestRunInspect_EffectiveOnNonWAL(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"manifest", "file.bin", "--effective"}, &stdout, &stderr)
	assert.Equal(t, 1, code, "exit code = %d, want 1", code)
	assert.Contains(t, stderr.String(), "--effective", "stderr should mention --effective, got: %s", stderr.String())
}

func TestRunInspect_FileNotFound(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"manifest", "/nonexistent/path/file.bin"}, &stdout, &stderr)
	assert.Equal(t, 1, code, "exit code = %d, want 1", code)
	assert.Contains(t, stderr.String(), "Error", "stderr should contain error, got: %s", stderr.String())
}

func TestRunInspect_Usage(t *testing.T) {
	t.Parallel()

	var buffer bytes.Buffer
	inspectUsage(&buffer)
	output := buffer.String()

	types := []string{"manifest", "i18n", "collection", "search", "wal"}
	for _, typ := range types {
		assert.Contains(t, output, typ, "usage text should contain type %q", typ)
	}

	assert.Contains(t, output, "--compact", "usage text should mention --compact flag")
	assert.Contains(t, output, "--effective", "usage text should mention --effective flag")
	assert.Contains(t, output, "--parse-values", "usage text should mention --parse-values flag")
}

func TestInspectHandlers_AllRegistered(t *testing.T) {
	t.Parallel()

	expectedTypes := []string{
		"manifest", "i18n", "collection", "search", "artefact", "bytecode", "wal",
		"template_ast", "type_data", "page_metadata", "annotation_entry", "generation_state",
		"export_cache", "wal_records", "task_config", "orchestrator_tasks", "storage_meta",
		"telemetry",
	}
	for _, typ := range expectedTypes {
		_, ok := inspectHandlers[typ]
		assert.True(t, ok, "inspectHandlers missing type %q", typ)
	}
}

func TestRunInspect_WAL(t *testing.T) {
	t.Parallel()

	data := buildTestWALEntry("my-key", "my-value", 1, 1700000000000000000, 0, nil)

	directory := t.TempDir()
	err := os.WriteFile(filepath.Join(directory, "test.wal"), data, 0o600)
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"wal", filepath.Join(directory, "test.wal")}, &stdout, &stderr)
	require.Equal(t, 0, code, "exit code = %d, stderr: %s", code, stderr.String())

	output := stdout.String()
	assert.Contains(t, output, "my-key", "output should contain key, got: %s", output)
	assert.Contains(t, output, "my-value", "output should contain value, got: %s", output)
	assert.Contains(t, output, "SET", "output should contain operation, got: %s", output)
	assert.Contains(t, output, `"entryCount": 1`, "output should contain entryCount, got: %s", output)
}

func TestRunInspect_WAL_Empty(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	err := os.WriteFile(filepath.Join(directory, "empty.wal"), nil, 0o600)
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"wal", filepath.Join(directory, "empty.wal")}, &stdout, &stderr)
	require.Equal(t, 0, code, "exit code = %d, stderr: %s", code, stderr.String())

	assert.Contains(t, stdout.String(), `"entryCount": 0`, "output should contain entryCount 0, got: %s", stdout.String())
}

func TestRunInspect_WAL_Effective(t *testing.T) {
	t.Parallel()

	data := slices.Concat(
		buildTestWALEntry("key1", "v1", 1, 1000000000000000000, 0, nil),
		buildTestWALEntry("key2", "only", 1, 1000000000000000001, 0, nil),
		buildTestWALEntry("key1", "v2", 1, 1000000000000000002, 0, nil),
	)

	directory := t.TempDir()
	err := os.WriteFile(filepath.Join(directory, "test.wal"), data, 0o600)
	require.NoError(t, err)

	walFile := filepath.Join(directory, "test.wal")

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"wal", walFile, "--effective"}, &stdout, &stderr)
	require.Equal(t, 0, code, "exit code = %d, stderr: %s", code, stderr.String())

	output := stdout.String()
	assert.Contains(t, output, `"entryCount": 2`, "effective should have 2 entries, got: %s", output)
	assert.Contains(t, output, `"originalEntryCount": 3`, "should report original count of 3, got: %s", output)

	assert.NotContains(t, output, `"v1"`, "effective should not contain superseded value v1, got: %s", output)
	assert.Contains(t, output, `"v2"`, "effective should contain latest value v2, got: %s", output)

	stdout.Reset()
	stderr.Reset()
	code = RunInspectWithIO(t.Context(), []string{"--effective", "wal", walFile}, &stdout, &stderr)
	require.Equal(t, 0, code, "flag-first: exit code = %d, stderr: %s", code, stderr.String())
	assert.Contains(t, stdout.String(), `"entryCount": 2`, "flag-first: effective should have 2 entries, got: %s", stdout.String())
}

func TestRunInspect_WAL_ParseValues(t *testing.T) {
	t.Parallel()

	jsonValue := `{"name":"widget","count":3}`
	data := buildTestWALEntry("my-key", jsonValue, 1, 1700000000000000000, 0, nil)

	directory := t.TempDir()
	walFile := filepath.Join(directory, "test.wal")
	err := os.WriteFile(walFile, data, 0o600)
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"wal", walFile}, &stdout, &stderr)
	require.Equal(t, 0, code, "exit code = %d, stderr: %s", code, stderr.String())

	assert.Contains(t, stdout.String(), `"value": "{\"name\":\"widget\"`, "without --parse-values, value should be a string, got: %s", stdout.String())

	stdout.Reset()
	stderr.Reset()
	code = RunInspectWithIO(t.Context(), []string{"wal", walFile, "--parse-values"}, &stdout, &stderr)
	require.Equal(t, 0, code, "exit code = %d, stderr: %s", code, stderr.String())
	output := stdout.String()

	assert.Contains(t, output, `"name": "widget"`, "with --parse-values, value should be parsed JSON, got: %s", output)
	assert.Contains(t, output, `"count": 3`, "with --parse-values, parsed value should have count, got: %s", output)
}

func TestRunInspect_WAL_ParseValues_NonJSON(t *testing.T) {
	t.Parallel()

	data := buildTestWALEntry("key", "just-a-string", 1, 1700000000000000000, 0, nil)

	directory := t.TempDir()
	walFile := filepath.Join(directory, "test.wal")
	err := os.WriteFile(walFile, data, 0o600)
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"wal", walFile, "--parse-values"}, &stdout, &stderr)
	require.Equal(t, 0, code, "exit code = %d, stderr: %s", code, stderr.String())
	assert.Contains(t, stdout.String(), `"just-a-string"`, "non-JSON value should remain a string, got: %s", stdout.String())
}

func TestParseWALValues(t *testing.T) {
	t.Parallel()

	result := parseWALValues(walInspectResult{
		EntryCount: 3,
		FileSize:   100,
		Entries: []walInspectEntry{
			{Index: 0, Key: "json-obj", Value: `{"a":1}`},
			{Index: 1, Key: "json-arr", Value: `[1,2,3]`},
			{Index: 2, Key: "plain", Value: "hello"},
		},
	})

	_, ok := result.Entries[0].Value.(map[string]any)
	assert.True(t, ok, "entry 0 value should be map, got %T", result.Entries[0].Value)

	_, ok = result.Entries[1].Value.([]any)
	assert.True(t, ok, "entry 1 value should be slice, got %T", result.Entries[1].Value)

	v, ok := result.Entries[2].Value.(string)
	assert.False(t, !ok || v != "hello", "entry 2 value should be string 'hello', got %v (%T)", result.Entries[2].Value, result.Entries[2].Value)
}

func TestParseWALValues_ScalarsUnchanged(t *testing.T) {
	t.Parallel()

	result := parseWALValues(walInspectResult{
		EntryCount: 2,
		FileSize:   50,
		Entries: []walInspectEntry{
			{Index: 0, Key: "num", Value: "42"},
			{Index: 1, Key: "bool", Value: "true"},
		},
	})

	v, ok := result.Entries[0].Value.(string)
	assert.False(t, !ok || v != "42", "numeric string should stay as string, got %v (%T)", result.Entries[0].Value, result.Entries[0].Value)
	v, ok = result.Entries[1].Value.(string)
	assert.False(t, !ok || v != "true", "boolean string should stay as string, got %v (%T)", result.Entries[1].Value, result.Entries[1].Value)
}

func TestEffectiveWALResult_DeduplicatesKeys(t *testing.T) {
	t.Parallel()

	full := walInspectResult{
		EntryCount: 4,
		FileSize:   1000,
		Entries: []walInspectEntry{
			{Index: 0, Operation: "SET", Key: "a", Value: "a1"},
			{Index: 1, Operation: "SET", Key: "b", Value: "b1"},
			{Index: 2, Operation: "SET", Key: "a", Value: "a2"},
			{Index: 3, Operation: "SET", Key: "c", Value: "c1"},
		},
	}

	result := effectiveWALResult(full)

	assert.Equal(t, 3, result.EntryCount, "entryCount = %d, want 3", result.EntryCount)
	assert.Equal(t, 4, result.OriginalEntryCount, "originalEntryCount = %d, want 4", result.OriginalEntryCount)
	assert.Equal(t, 1000, result.FileSize, "fileSize = %d, want 1000", result.FileSize)

	keys := make([]string, len(result.Entries))
	for i, e := range result.Entries {
		keys[i] = e.Key + "=" + e.Value.(string)
	}
	want := "b=b1,a=a2,c=c1"
	got := strings.Join(keys, ",")
	assert.Equal(t, want, got, "effective entries = %s, want %s", got, want)
}

func TestEffectiveWALResult_RespectsDelete(t *testing.T) {
	t.Parallel()

	full := walInspectResult{
		EntryCount: 3,
		FileSize:   500,
		Entries: []walInspectEntry{
			{Index: 0, Operation: "SET", Key: "a", Value: "val"},
			{Index: 1, Operation: "SET", Key: "b", Value: "val"},
			{Index: 2, Operation: "DELETE", Key: "a"},
		},
	}

	result := effectiveWALResult(full)

	assert.Equal(t, 2, result.EntryCount, "entryCount = %d, want 2", result.EntryCount)

	assert.Equal(t, "DELETE", result.Entries[1].Operation, "entry for 'a' op = %s, want DELETE", result.Entries[1].Operation)
}

func TestEffectiveWALResult_DiscardBeforeClear(t *testing.T) {
	t.Parallel()

	full := walInspectResult{
		EntryCount: 4,
		FileSize:   800,
		Entries: []walInspectEntry{
			{Index: 0, Operation: "SET", Key: "old", Value: "stale"},
			{Index: 1, Operation: "CLEAR", Key: ""},
			{Index: 2, Operation: "SET", Key: "new1", Value: "fresh1"},
			{Index: 3, Operation: "SET", Key: "new2", Value: "fresh2"},
		},
	}

	result := effectiveWALResult(full)

	assert.Equal(t, 2, result.EntryCount, "entryCount = %d, want 2", result.EntryCount)
	for _, e := range result.Entries {
		assert.NotEqual(t, "old", e.Key, "entry before CLEAR should be discarded")
	}
}

func TestEffectiveWALResult_Empty(t *testing.T) {
	t.Parallel()

	result := effectiveWALResult(walInspectResult{})
	assert.Equal(t, 0, result.EntryCount, "entryCount = %d, want 0", result.EntryCount)
}

func TestDisplayBytes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		want string
		in   []byte
	}{
		{name: "empty", in: nil, want: ""},
		{name: "valid utf8", in: []byte("hello"), want: "hello"},
		{name: "invalid utf8", in: []byte{0xff, 0xfe}, want: "0xfffe"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := displayBytes(tc.in)
			assert.Equal(t, tc.want, got, "displayBytes(%v) = %q, want %q", tc.in, got, tc.want)
		})
	}
}

const (
	walFormatVersionForTest uint8 = 1
)

func buildTestWALEntry(key, value string, op uint8, timestamp, expiresAt int64, tags []string) []byte {
	keyBytes := []byte(key)
	valueBytes := []byte(value)

	tagsSize := 0
	for _, tag := range tags {
		tagsSize += 2 + len(tag)
	}

	payloadSize := 1 + 1 + 8 + 8 + 4 + len(keyBytes) + 4 + len(valueBytes) + 2 + tagsSize
	payload := make([]byte, payloadSize)

	offset := 0
	payload[offset] = walFormatVersionForTest
	offset++
	payload[offset] = op
	offset++
	binary.BigEndian.PutUint64(payload[offset:], uint64(timestamp))
	offset += 8
	binary.BigEndian.PutUint64(payload[offset:], uint64(expiresAt))
	offset += 8
	binary.BigEndian.PutUint32(payload[offset:], uint32(len(keyBytes)))
	offset += 4
	copy(payload[offset:], keyBytes)
	offset += len(keyBytes)
	binary.BigEndian.PutUint32(payload[offset:], uint32(len(valueBytes)))
	offset += 4
	copy(payload[offset:], valueBytes)
	offset += len(valueBytes)
	binary.BigEndian.PutUint16(payload[offset:], uint16(len(tags)))
	offset += 2
	for _, tag := range tags {
		binary.BigEndian.PutUint16(payload[offset:], uint16(len(tag)))
		offset += 2
		copy(payload[offset:], tag)
		offset += len(tag)
	}

	checksum := crc32.Checksum(payload, crc32.MakeTable(crc32.IEEE))

	crcAndPayload := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(crcAndPayload[:4], checksum)
	copy(crcAndPayload[4:], payload)

	result := make([]byte, 4+len(crcAndPayload))
	binary.BigEndian.PutUint32(result[:4], uint32(len(crcAndPayload)))
	copy(result[4:], crcAndPayload)

	return result
}

func buildTestManifestFile(t *testing.T) []byte {
	t.Helper()
	data, err := manifest_pwk.EncodeManifest(nil, &manifest_pwk.Manifest{
		Pages: map[string]manifest_pwk.ManifestPageEntry{
			"pages/index.pk": {
				PackagePath:        "example.com/app/pages/index",
				OriginalSourcePath: "pages/index.pk",
				RoutePatterns:      map[string]string{"en": "/inspect-route"},
			},
		},
		WebsiteConfigFingerprint: "fingerprint-abc",
	})
	require.NoError(t, err)
	return data
}

func buildTestI18nFile(t *testing.T) []byte {
	t.Helper()
	data, err := i18n_pwk.EncodeI18nManifest(nil, &i18n_pwk.I18nManifest{
		DefaultLocale: "en-GB",
		Locales: []i18n_pwk.LocaleData{{
			Locale: "en-GB",
			Entries: []i18n_pwk.TranslationEntry{{
				Key:      "greeting.hello",
				Template: "Hello, colour",
			}},
		}},
	})
	require.NoError(t, err)
	return data
}

func buildTestCollectionFile(t *testing.T) []byte {
	t.Helper()
	data, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection([]collection_dto.ContentItem{
		{ID: "1", Slug: "posts/hello", Metadata: map[string]any{"Title": "Hello inspector"}},
	})
	require.NoError(t, err)
	return data
}

func buildTestSearchFile(t *testing.T) []byte {
	t.Helper()
	data, err := search_index_pwk.EncodeSearchIndex(nil, &search_index_pwk.SearchIndex{
		CollectionName: "docs",
		Language:       "english",
		Terms: []search_index_pwk.Term{{
			Text:     "periwinkl",
			Original: "periwinkle",
			Postings: []search_index_pwk.Posting{{DocumentID: 0, TermFrequency: 2}},
		}},
		Documents:      []search_index_pwk.DocumentMetadata{{Route: "/docs/search-route", FieldLength: 4}},
		TotalDocuments: 1,
		VocabularySize: 1,
	})
	require.NoError(t, err)
	return data
}

func buildTestBytecodeFile(t *testing.T) []byte {
	t.Helper()
	directory := t.TempDir()
	store, err := pipit.NewDirectoryBytecodeStore(directory)
	require.NoError(t, err)
	interpreter := pipit.NewInterpreter(pipit.WithBytecodeStore(store))
	t.Cleanup(func() { _ = interpreter.Close() })
	compiled, err := interpreter.CompileFileSet(t.Context(), map[string]string{
		"main.go": "package main\n\nfunc inspectedEntrypoint() int { return 7 }\n",
	})
	require.NoError(t, err)
	path := filepath.Join(directory, "program.bin")
	require.NoError(t, pipit.SaveCompiledToFile(t.Context(), interpreter, path, compiled))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

type inspectFixture struct {
	build    func(t *testing.T) []byte
	typeName string
	fileName string
	marker   string
}

func inspectFixtures() []inspectFixture {
	return []inspectFixture{
		{typeName: "manifest", fileName: "manifest.bin", marker: "/inspect-route", build: buildTestManifestFile},
		{typeName: "i18n", fileName: "i18n.bin", marker: "greeting.hello", build: buildTestI18nFile},
		{typeName: "collection", fileName: "data.bin", marker: "Hello inspector", build: buildTestCollectionFile},
		{typeName: "search", fileName: "search_fast.bin", marker: "/docs/search-route", build: buildTestSearchFile},
		{typeName: "artefact", fileName: "artefact_row.bin", marker: "pages/inspected.pk", build: buildTestArtefactFile},
		{typeName: "storage_meta", fileName: "object.meta", marker: "inspected-meta-value", build: buildTestStorageMetaFile},
		{typeName: "wal_records", fileName: "task_record.bin", marker: "task-inspected", build: buildTestTaskRecordFile},
		{typeName: "bytecode", fileName: "bytecode-program.bin", marker: "inspectedEntrypoint", build: buildTestBytecodeFile},
		{typeName: "wal", fileName: "data.wal", marker: "wal-key", build: func(*testing.T) []byte {
			return buildTestWALEntry("wal-key", "wal-value", 1, 1700000000000000000, 0, nil)
		}},
	}
}

func buildTestArtefactFile(t *testing.T) []byte {
	t.Helper()
	data, err := registry_schema.EncodeArtefactMeta(&registry_dto.ArtefactMeta{
		ID:         "artefact-inspected",
		SourcePath: "pages/inspected.pk",
		ActualVariants: []registry_dto.Variant{{
			VariantID:  "source",
			StorageKey: "artefacts/inspected",
			MimeType:   "text/html",
			Status:     registry_dto.VariantStatusReady,
		}},
	})
	require.NoError(t, err)
	return data
}

func buildTestStorageMetaFile(t *testing.T) []byte {
	t.Helper()
	data, err := storage_schema.EncodeObjectMetadata(map[string]string{"inspected-meta-key": "inspected-meta-value"})
	require.NoError(t, err)
	return data
}

func buildTestTaskRecordFile(t *testing.T) []byte {
	t.Helper()
	data, err := persistence.TaskCodec{}.EncodeValue(&orchestrator_domain.Task{ID: "task-inspected", Executor: "inspector"})
	require.NoError(t, err)
	return data
}

func writeInspectFixture(t *testing.T, fileName string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), fileName)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func TestRunInspect_EveryKind(t *testing.T) {
	t.Parallel()

	for _, fixture := range inspectFixtures() {
		t.Run(fixture.typeName, func(t *testing.T) {
			t.Parallel()
			path := writeInspectFixture(t, fixture.fileName, fixture.build(t))

			for _, arguments := range [][]string{
				{fixture.typeName, path},
				{fixture.typeName, path, "--compact"},
				{path},
			} {
				var stdout, stderr bytes.Buffer
				code := RunInspectWithIO(t.Context(), arguments, &stdout, &stderr)
				require.Equal(t, 0, code, "arguments %v: stderr: %s", arguments, stderr.String())
				assert.Contains(t, stdout.String(), fixture.marker, "arguments %v", arguments)
				assert.True(t, json.ValidString(stdout.String()), "arguments %v: output is not valid JSON: %s", arguments, stdout.String())
			}
		})
	}
}

func TestRunInspect_PeriwinkleEnvelope(t *testing.T) {
	t.Parallel()

	path := writeInspectFixture(t, "manifest.bin", buildTestManifestFile(t))

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"manifest", path}, &stdout, &stderr)
	require.Equal(t, 0, code, "stderr: %s", stderr.String())

	var envelope struct {
		Payload               map[string]any `json:"payload"`
		Revision              string         `json:"revision"`
		SchemaCompatibilityID string         `json:"schemaCompatibilityID"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &envelope))
	assert.Equal(t, "V1", envelope.Revision)
	assert.Equal(t, "0x7d29ddeefa4c5c4b", envelope.SchemaCompatibilityID)
	assert.Equal(t, "fingerprint-abc", envelope.Payload["WebsiteConfigFingerprint"])
}

func TestRunInspect_CollectionShape(t *testing.T) {
	t.Parallel()

	path := writeInspectFixture(t, "data.bin", buildTestCollectionFile(t))

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"collection", path, "--compact"}, &stdout, &stderr)
	require.Equal(t, 0, code, "stderr: %s", stderr.String())

	var result struct {
		Items []struct {
			Metadata map[string]any `json:"metadata"`
			Route    string         `json:"route"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result))
	require.Len(t, result.Items, 1)
	assert.Equal(t, "posts/hello", result.Items[0].Route)
	assert.Equal(t, "Hello inspector", result.Items[0].Metadata["Title"])
}

func TestDetectInspectType(t *testing.T) {
	t.Parallel()

	for _, fixture := range inspectFixtures() {
		t.Run(fixture.typeName, func(t *testing.T) {
			t.Parallel()
			detected, err := detectInspectType(fixture.fileName, fixture.build(t))
			require.NoError(t, err)
			assert.Equal(t, fixture.typeName, detected)
		})
	}
}

func TestDetectInspectType_UnknownPeriwinkleSchema(t *testing.T) {
	t.Parallel()

	data := make([]byte, wire.HeaderSize)
	header := wire.Header{
		TotalByteLength:       wire.HeaderSize,
		FormatVersion:         wire.FormatVersionV1,
		SchemaCompatibilityID: 0x0123456789abcdef,
		RootSectionID:         wire.SectionIDFirstSchema,
	}
	require.NoError(t, wire.WriteFrameDirectory(data, header, nil))

	_, err := detectInspectType("other.bin", data)
	require.ErrorIs(t, err, errInspectUnknownSchema)
}

func TestRunInspect_UnknownFile(t *testing.T) {
	t.Parallel()

	path := writeInspectFixture(t, "mystery.bin", []byte("this is not a binary piko file at all"))

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{path}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "cannot detect the file type")
}

func TestRunInspect_EffectiveOnDetectedNonWAL(t *testing.T) {
	t.Parallel()

	path := writeInspectFixture(t, "manifest.bin", buildTestManifestFile(t))

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{path, "--effective"}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "--effective is only valid for the wal type")
}

func TestRunInspect_TooManyArguments(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{"manifest", "a.bin", "b.bin"}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "piko inspect")
}

func TestRunInspect_CorruptFile(t *testing.T) {
	t.Parallel()

	for _, fixture := range inspectFixtures() {
		if fixture.typeName == "wal" {
			continue
		}
		t.Run(fixture.typeName, func(t *testing.T) {
			t.Parallel()
			original := fixture.build(t)

			corruptions := map[string][]byte{
				"truncated":     original[:len(original)/2],
				"flipped bytes": flipEveryNthByte(original, 7),
				"empty":         {},
			}
			for name, data := range corruptions {
				path := writeInspectFixture(t, fixture.fileName, data)
				var stdout, stderr bytes.Buffer
				code := RunInspectWithIO(t.Context(), []string{fixture.typeName, path}, &stdout, &stderr)
				assert.Equal(t, 1, code, "%s: want failure, stdout: %s", name, stdout.String())
				assert.Contains(t, stderr.String(), "Error", "%s", name)
				assert.NotContains(t, stderr.String(), "panicked", "%s", name)
			}
		})
	}
}

func flipEveryNthByte(data []byte, step int) []byte {
	flipped := slices.Clone(data)
	for index := step; index < len(flipped); index += step {
		flipped[index] ^= 0xff
	}
	return flipped
}

func TestInspectLimits_UseTheRuntimeReaders(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pagecontract_adapters.ManifestFrameLimits(), manifestSchema.limits.forRoot(anyRoot))
	assert.Equal(t, uint64(pagecontract_adapters.DefaultManifestMaxBytes), manifestSchema.limits.forRoot(anyRoot).MaxBytes)
	assert.Equal(t, uint64(i18n_adapters.ManifestMaxBytes), i18nSchema.limits.forRoot(anyRoot).MaxBytes)
	assert.Equal(t, new(collection_adapters.CollectionVerifyLimits()), collectionSchema.limits.forRoot(anyRoot))

	readLimit := uint64(inspectReadLimit())
	for typeName, handler := range inspectHandlers {
		if handler.schema == nil {
			continue
		}
		assert.GreaterOrEqual(t, readLimit, handler.schema.limits.maxBytes(), "the read limit must not hide the %s limit", typeName)
	}
}

func TestRunInspectHandler(t *testing.T) {
	t.Parallel()

	handlers := map[string]inspectHandler{
		"panics": {inspect: func(context.Context, []byte) (any, error) { panic("decoder exploded") }},
		"fails":  {inspect: func(context.Context, []byte) (any, error) { return nil, errors.New("bad frame") }},
		"works":  {inspect: func(_ context.Context, data []byte) (any, error) { return len(data), nil }},
	}
	testCases := []struct {
		wantResult any
		name       string
		typeName   string
		wantStderr string
		wantCode   int
	}{
		{name: "recovers a panic", typeName: "panics", wantCode: 1, wantStderr: "decoder panicked: decoder exploded"},
		{name: "reports an error", typeName: "fails", wantCode: 1, wantStderr: "Error inspecting fails: bad frame"},
		{name: "rejects an unknown type", typeName: "missing", wantCode: 1, wantStderr: "Unknown type: missing"},
		{name: "returns the result", typeName: "works", wantCode: 0, wantResult: 3},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			result, code := runInspectHandler(t.Context(), handlers, testCase.typeName, []byte("abc"), &stderr)
			assert.Equal(t, testCase.wantCode, code)
			assert.Equal(t, testCase.wantResult, result)
			if testCase.wantStderr == "" {
				assert.Empty(t, stderr.String())
				return
			}
			assert.Contains(t, stderr.String(), testCase.wantStderr)
		})
	}
}

func TestValidateWALOnlyFlags(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		typeName   string
		wantStderr string
		flags      inspectFlags
		want       bool
	}{
		{name: "wal accepts every flag", typeName: inspectTypeWAL, flags: inspectFlags{effective: true, parseValues: true}, want: true},
		{name: "other kinds accept no wal flag", typeName: inspectTypeManifest, want: true},
		{name: "effective needs wal", typeName: inspectTypeManifest, flags: inspectFlags{effective: true}, wantStderr: "--effective is only valid"},
		{name: "parse-values needs wal", typeName: inspectTypeSearch, flags: inspectFlags{parseValues: true}, wantStderr: "--parse-values is only valid"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			assert.Equal(t, testCase.want, validateWALOnlyFlags(testCase.typeName, testCase.flags, &stderr))
			if testCase.wantStderr == "" {
				assert.Empty(t, stderr.String())
				return
			}
			assert.Contains(t, stderr.String(), testCase.wantStderr)
			assert.Contains(t, stderr.String(), "Usage:")
		})
	}
}

func TestRunInspect_DetectedTypeRejectsWALFlags(t *testing.T) {
	t.Parallel()

	path := writeInspectFixture(t, "manifest.bin", buildTestManifestFile(t))

	var stdout, stderr bytes.Buffer
	code := RunInspectWithIO(t.Context(), []string{path, "--effective"}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "--effective is only valid")
}

func TestMarshalAndPrint(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		result     any
		name       string
		wantStdout string
		wantStderr string
		flags      inspectFlags
		wantCode   int
	}{
		{name: "compact raw JSON is printed as is", result: rawJSON(`{"a":1}`), flags: inspectFlags{compact: true}, wantStdout: "{\"a\":1}\n"},
		{name: "raw JSON is indented", result: rawJSON(`{"a":1}`), wantStdout: "{\n  \"a\": 1\n}\n"},
		{name: "malformed raw JSON fails", result: rawJSON(`{"a":`), wantCode: 1, wantStderr: "Error marshalling JSON"},
		{name: "compact value is marshalled", result: map[string]int{"a": 1}, flags: inspectFlags{compact: true}, wantStdout: "{\"a\":1}\n"},
		{name: "value is indented", result: map[string]int{"a": 1}, wantStdout: "{\n  \"a\": 1\n}\n"},
		{name: "unmarshallable value fails", result: make(chan int), wantCode: 1, wantStderr: "Error marshalling JSON"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := marshalAndPrint(testCase.result, testCase.flags, &stdout, &stderr)
			assert.Equal(t, testCase.wantCode, code)
			assert.Equal(t, testCase.wantStdout, stdout.String())
			if testCase.wantStderr != "" {
				assert.Contains(t, stderr.String(), testCase.wantStderr)
			}
		})
	}
}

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

package piko

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap"
)

const (
	codeOnlyEnvironmentTagsPath = "testdata/environment_tags_not_read_by_new.txt"
	environmentProbeNumber      = "4242"
)

type environmentTaggedField struct {
	fieldType reflect.Type
	tag       string
	path      []int
}

func collectEnvironmentTaggedFields(structType reflect.Type, prefix []int) []environmentTaggedField {
	var fields []environmentTaggedField
	for index := range structType.NumField() {
		field := structType.Field(index)
		path := append(slices.Clone(prefix), index)
		if tag, tagged := field.Tag.Lookup("env"); tagged && tag != "" {
			fields = append(fields, environmentTaggedField{tag: tag, path: path, fieldType: field.Type})
			continue
		}
		nested := field.Type
		if nested.Kind() == reflect.Pointer {
			nested = nested.Elem()
		}
		if nested.Kind() == reflect.Struct && field.IsExported() {
			fields = append(fields, collectEnvironmentTaggedFields(nested, path)...)
		}
	}
	return fields
}

func environmentVariablesReadByNew() map[string]struct{} {
	read := make(map[string]struct{})
	_, _ = environmentDefaultOptions(func(name string) string {
		read[name] = struct{}{}
		return ""
	})
	return read
}

func environmentProbeValue(fieldType reflect.Type, current reflect.Value) string {
	if fieldType.Kind() == reflect.Pointer {
		fieldType = fieldType.Elem()
		if !current.IsNil() {
			current = current.Elem()
		} else {
			current = reflect.Zero(fieldType)
		}
	}
	if fieldType == reflect.TypeFor[time.Duration]() {
		return "7m"
	}
	switch fieldType.Kind() {
	case reflect.Bool:
		return fmt.Sprint(!current.Bool())
	case reflect.Float32, reflect.Float64:
		return "0.42"
	case reflect.Slice:
		return "probe-a,probe-b"
	case reflect.Map:
		return "probe=1"
	default:
		return environmentProbeNumber
	}
}

func formatConfigValue(value reflect.Value) string {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return ""
		}
		value = value.Elem()
	}
	return fmt.Sprint(value.Interface())
}

func readCodeOnlyEnvironmentTags(t *testing.T) []string {
	t.Helper()
	content, err := os.ReadFile(codeOnlyEnvironmentTagsPath)
	require.NoError(t, err)
	var tags []string
	for line := range strings.SplitSeq(string(content), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			tags = append(tags, line)
		}
	}
	slices.Sort(tags)
	return tags
}

func serverConfigEnvironmentTags(t *testing.T) ([]environmentTaggedField, []environmentTaggedField) {
	t.Helper()
	fields := collectEnvironmentTaggedFields(reflect.TypeFor[bootstrap.ServerConfig](), nil)
	require.NotEmpty(t, fields)
	read := environmentVariablesReadByNew()
	var honoured, codeOnly []environmentTaggedField
	for _, field := range fields {
		if _, isRead := read[field.tag]; isRead {
			honoured = append(honoured, field)
			continue
		}
		codeOnly = append(codeOnly, field)
	}
	return honoured, codeOnly
}

func TestNew_EveryEnvironmentTagIsReadOrListedAsCodeOnly(t *testing.T) {
	t.Parallel()

	_, codeOnly := serverConfigEnvironmentTags(t)
	unread := make(map[string]struct{}, len(codeOnly))
	for _, field := range codeOnly {
		unread[field.tag] = struct{}{}
	}

	listed := readCodeOnlyEnvironmentTags(t)
	for _, tag := range slices.Sorted(maps.Keys(unread)) {
		assert.Contains(t, listed, tag,
			"env tag %s is not read by piko.New; read it in environmentDefaultOptions so it is honoured, or list it in %s if the setting is code-only", tag, codeOnlyEnvironmentTagsPath)
	}
	for _, tag := range listed {
		_, stillUnread := unread[tag]
		assert.True(t, stillUnread, "%s lists %s, which piko.New now reads or which no longer exists; remove it", codeOnlyEnvironmentTagsPath, tag)
	}
}

func TestNew_HonoursEveryEnvironmentTagItReads(t *testing.T) {
	honoured, _ := serverConfigEnvironmentTags(t)
	require.NotEmpty(t, honoured, "piko.New reads at least PIKO_PORT and PIKO_HEALTH_PROBE_PORT")

	baseline := reflect.ValueOf(resolvedServerConfig(t)).Elem()
	for _, field := range honoured {
		t.Run(field.tag, func(t *testing.T) {
			value := environmentProbeValue(field.fieldType, baseline.FieldByIndex(field.path))
			t.Setenv(field.tag, value)

			resolved := reflect.ValueOf(resolvedServerConfig(t)).Elem().FieldByIndex(field.path)

			assert.Equal(t, value, formatConfigValue(resolved), "%s set in the environment must reach the server configuration through piko.New", field.tag)
		})
	}
}

func TestNew_IgnoresEveryCodeOnlyEnvironmentTag(t *testing.T) {
	_, codeOnly := serverConfigEnvironmentTags(t)

	baseDirectory := t.TempDir()
	baselineConfig := resolvedServerConfig(t, WithBaseDir(baseDirectory))
	baseline := reflect.ValueOf(baselineConfig).Elem()
	for _, field := range codeOnly {
		t.Setenv(field.tag, environmentProbeValue(field.fieldType, baseline.FieldByIndex(field.path)))
	}

	assert.Equal(t, baselineConfig, resolvedServerConfig(t, WithBaseDir(baseDirectory)), "piko.New must not read a code-only env tag")
}

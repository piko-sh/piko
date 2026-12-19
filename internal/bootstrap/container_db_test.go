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

package bootstrap

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/persistence"
	"piko.sh/piko/internal/registry/registry_schema"
	"piko.sh/piko/internal/storage/storage_schema"
)

func TestContainer_TaskDataCodecReadsTheConfig(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	assert.Equal(t, orchestrator_domain.TaskDataCodec{}, c.taskDataCodec(), "unset limits keep the defaults")

	c.serverConfig.Build.TaskDataMaxBytes = new(int64(1 << 20))
	c.serverConfig.Build.TaskConfigMaxBytes = new(int64(-1))
	c.serverConfig.Build.TaskDataMaxDepth = new(16)
	c.serverConfig.Build.TaskDataMaxValues = new(-3)
	assert.Equal(t, orchestrator_domain.TaskDataCodec{MaxDataBytes: 1 << 20, MaxConfigBytes: -1, MaxDataDepth: 16, MaxDataValues: -3}, c.taskDataCodec())
}

func TestTaskAndRecordConfigDefaultsMatchTheCode(t *testing.T) {
	t.Parallel()

	for field, want := range map[string]int64{
		"TaskDataMaxBytes":                orchestrator_domain.DefaultMaxTaskDataBytes,
		"TaskConfigMaxBytes":              orchestrator_domain.DefaultMaxTaskConfigBytes,
		"TaskDataMaxDepth":                orchestrator_domain.DefaultMaxTaskDataDepth,
		"TaskDataMaxValues":               orchestrator_domain.DefaultMaxTaskDataValues,
		"PersistenceMaxRecordBytes":       persistence.DefaultMaxRecordBytes,
		"RegistryMetadataMaxBytes":        registry_schema.DefaultMaxMetadataBytes,
		"StorageObjectMetadataMaxBytes":   storage_schema.DefaultMaxObjectMetadataBytes,
		"StorageTransformerChainMaxBytes": storage_schema.DefaultMaxTransformerChainBytes,
	} {
		structField, found := reflect.TypeFor[config.BuildModeConfig]().FieldByName(field)
		require.True(t, found, field)
		assert.Equal(t, strconv.FormatInt(want, 10), structField.Tag.Get("default"), field)
	}
}

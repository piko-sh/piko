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

//go:build integration

package registry_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/tests/testutil"
)

func TestSQLiteArtefactSurvivesRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "restart.db")
	require.NoError(t, testutil.RunRegistryMigrations(dbPath), "running registry migrations")

	artefact := buildArtefact("restart-1", "source/restart1")
	variant := buildVariant("full", "full/restart1")
	variant.ContentHash = "content-hash-restart"
	variant.SRIHash = "sha384-restart"
	variant.SizeBytes = 4096
	variant.MetadataTags.SetByName("encoding", "br")
	variant.Producer = registry_dto.ProducerBuild
	variant.Kind = registry_dto.KindDerived
	variant.Transform = registry_dto.VariantTransform{ParentVariantID: "source", CapabilityName: "image-transform", CapabilityVersion: 2}
	variant.Transform.Params.SetByName("width", "640")
	artefact.ActualVariants = append(artefact.ActualVariants, variant)

	first, firstDatabase := openSQLiteStore(t, dbPath)
	upsert(t, first, artefact)
	want, err := first.GetArtefact(ctx(t), "restart-1")
	require.NoError(t, err)
	require.NoError(t, firstDatabase.Close())

	second, secondDatabase := openSQLiteStore(t, dbPath)
	defer func() { require.NoError(t, secondDatabase.Close()) }()
	got, err := second.GetArtefact(ctx(t), "restart-1")
	require.NoError(t, err, "the artefact must be readable after the database is opened again")
	assert.Equal(t, want, got, "the artefact read after a restart must equal the one read before it")

	full := findVariant(got, "full")
	require.NotNil(t, full)
	assert.Equal(t, "content-hash-restart", full.ContentHash)
	assert.Equal(t, "sha384-restart", full.SRIHash)
	width, ok := full.Transform.Params.GetByName("width")
	assert.True(t, ok)
	assert.Equal(t, "640", width)
}

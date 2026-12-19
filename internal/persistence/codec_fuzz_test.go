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
package persistence

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/persistence/persistence_schema/wal_records_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
	"piko.sh/piko/internal/registry/registry_dto"
)

func FuzzArtefactMetaCodecDecodeValue(f *testing.F) {
	sealed, err := ArtefactMetaCodec{}.EncodeValue(&registry_dto.ArtefactMeta{
		ID:         "artefact-fuzz",
		ReleaseID:  "release-fuzz",
		SourcePath: "pages/fuzz.pk",
		Status:     registry_dto.VariantStatusReady,
		ActualVariants: []registry_dto.Variant{{
			VariantID:  "source",
			StorageKey: "artefacts/fuzz",
			MimeType:   "text/html",
			Status:     registry_dto.VariantStatusReady,
		}},
	})
	require.NoError(f, err)
	view, err := wal_records_pwk.OpenArtefactRecordLatest(sealed, nil)
	require.NoError(f, err)
	unsealed, err := wal_records_pwk.EncodeArtefactRecord(nil, new(view.Decode()), wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, sealed, unsealed)

	f.Fuzz(func(t *testing.T, data []byte) {
		artefact, decodeErr := ArtefactMetaCodec{}.DecodeValue(data)
		if decodeErr != nil {
			require.Nil(t, artefact, "a failed decode returned an artefact")
		} else {
			require.NotNil(t, artefact, "a successful decode returned no artefact")
		}
		opened, openErr := wal_records_pwk.OpenArtefactRecordLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}

func FuzzTaskCodecDecodeValue(f *testing.F) {
	now := time.Unix(1_700_000_000, 0)
	sealed, err := TaskCodec{}.EncodeValue(&orchestrator_domain.Task{
		ID:         "task-fuzz",
		WorkflowID: "workflow-fuzz",
		Executor:   "image.process",
		Status:     orchestrator_domain.StatusPending,
		Payload:    map[string]any{"width": int64(640), "tags": []any{"a", "b"}, "nested": map[string]any{"ok": true}},
		Result:     map[string]any{"bytes": int64(1024)},
		Rerun:      &orchestrator_domain.RerunRequest{ID: "rerun-fuzz", Payload: map[string]any{"retry": true}},
		CreatedAt:  now,
		UpdatedAt:  now,
		ExecuteAt:  now,
	})
	require.NoError(f, err)
	view, err := wal_records_pwk.OpenTaskRecordLatest(sealed, nil)
	require.NoError(f, err)
	unsealed, err := wal_records_pwk.EncodeTaskRecord(nil, new(view.Decode()), wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, sealed, unsealed)

	f.Fuzz(func(t *testing.T, data []byte) {
		task, decodeErr := TaskCodec{}.DecodeValue(data)
		if decodeErr != nil {
			require.Nil(t, task, "a failed decode returned a task")
		} else {
			require.NotNil(t, task, "a successful decode returned no task")
		}
		opened, openErr := wal_records_pwk.OpenTaskRecordLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}

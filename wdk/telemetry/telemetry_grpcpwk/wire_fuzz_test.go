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
package telemetry_grpcpwk

import (
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

func FuzzOpenTelemetryFrames(f *testing.F) {
	batch, err := fullBatch().Marshal()
	require.NoError(f, err)
	ack, err := (&IngestAck{OK: true, Frames: 1, Events: 2, Message: "ok"}).Marshal()
	require.NoError(f, err)
	view, err := telemetry_pwk.OpenTelemetryBatchLatest(batch, nil)
	require.NoError(f, err)
	unsealed, err := telemetry_pwk.EncodeTelemetryBatch(nil, new(view.Decode()), wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, batch, ack, unsealed)

	f.Fuzz(func(t *testing.T, data []byte) {
		var decodedBatch Batch
		if decodeErr := decodedBatch.Unmarshal(data); decodeErr != nil {
			require.Zero(t, decodedBatch, "a failed decode changed the batch")
		}
		var decodedAck IngestAck
		if decodeErr := decodedAck.Unmarshal(data); decodeErr != nil {
			require.Zero(t, decodedAck, "a failed decode changed the acknowledgement")
		}
		if opened, openErr := telemetry_pwk.OpenTelemetryBatchLatest(data, pwkframe.EmbeddedLimits()); openErr == nil {
			_ = opened.Decode()
		}
		if opened, openErr := telemetry_pwk.OpenIngestAckLatest(data, pwkframe.EmbeddedLimits()); openErr == nil {
			_ = opened.Decode()
		}
	})
}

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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

func TestUnconfiguredTelemetryEnforcesItsPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	unsealed, err := telemetry_pwk.EncodeIngestAck(nil, &telemetry_pwk.IngestAck{Message: "ok"}, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = telemetry_pwk.OpenIngestAckLatest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a frame without a checksum")

	var ack IngestAck
	require.Error(t, ack.Unmarshal(unsealed), "an unconfigured package still requires a checksum")
	limits := telemetryBatchDefault.Limits()
	assert.Equal(t, uint64(MaxMessageSize), limits.MaxBytes)
	assert.Equal(t, uint32(maxStringBytes), limits.MaxStringBytes)
	assert.False(t, limits.RequireFingerprint, "compatible senders stay readable")
}

func TestConfigureFrameLimitsBoundsTelemetryFrames(t *testing.T) {
	t.Cleanup(resetFrameLimits)
	frame, err := (&IngestAck{Message: "accepted"}).Marshal()
	require.NoError(t, err)

	ConfigureFrameLimits(FrameLimits{MaxMessageSize: 16})
	var ack IngestAck
	require.ErrorIs(t, ack.Unmarshal(frame), wire.ErrLimitExceeded)
	_, err = (&IngestAck{Message: "accepted"}).Marshal()
	require.ErrorIs(t, err, ErrFrameTooLarge, "senders check frames against the same limits")
}

func resetFrameLimits() {
	telemetryBatchDefault.Reset()
	ingestAckDefault.Reset()
}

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
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

// FrameLimits sets the process defaults for telemetry encoding and verification.
//
// NewServer uses its own ServerOptions to verify incoming frames. Zero fields keep the
// package defaults.
type FrameLimits struct {
	// MaxMessageSize limits each frame to 16 MiB by default.
	MaxMessageSize uint64

	// MaxRecordsTotal limits each frame to 1,048,576 records by default.
	MaxRecordsTotal uint64

	// MaxStringBytes limits each string to 1 MiB by default.
	MaxStringBytes uint32

	// MaxSequenceLength limits each sequence to 1,048,576 elements by default.
	MaxSequenceLength uint32
}

var (
	// telemetryBatchDefault holds the limits registered for telemetry batch frames.
	telemetryBatchDefault = pwkframe.NewRootDefault(telemetry_pwk.SetTelemetryBatchDefaultLimits,
		func() *wire.VerifyLimits { return FrameLimits{}.verifyLimits() })

	// ingestAckDefault holds the limits registered for acknowledgement frames.
	ingestAckDefault = pwkframe.NewRootDefault(telemetry_pwk.SetIngestAckDefaultLimits,
		func() *wire.VerifyLimits { return FrameLimits{}.verifyLimits() })
)

// ConfigureFrameLimits sets the verification limits for batches and acknowledgements.
//
// Clients check outgoing frames against these limits. The zero CodecV2 applies them on
// receipt. Frames need a valid checksum, but compatible schema revisions are accepted so
// peers can upgrade independently.
//
// Takes limits (FrameLimits) which sets the bounds and uses defaults for zero fields.
func ConfigureFrameLimits(limits FrameLimits) {
	telemetryBatchDefault.Set(limits.verifyLimits())
	ingestAckDefault.Set(limits.verifyLimits())
}

// TelemetryBatchFrameLimits copies the registered batch limits.
//
// Takes options (...wire.VerifyOption) which change only the copy.
//
// Returns *wire.VerifyLimits which the caller may modify.
func TelemetryBatchFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return telemetryBatchDefault.Limits(options...)
}

// IngestAckFrameLimits copies the registered acknowledgement limits.
//
// Takes options (...wire.VerifyOption) which change only the copy.
//
// Returns *wire.VerifyLimits which the caller may modify.
func IngestAckFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return ingestAckDefault.Limits(options...)
}

// verifyLimits builds the verification limits the fields describe.
//
// Returns *wire.VerifyLimits which requires a checksum.
func (l FrameLimits) verifyLimits() *wire.VerifyLimits {
	return newFrameLimits(
		cmp.Or(l.MaxMessageSize, MaxMessageSize),
		cmp.Or(l.MaxStringBytes, maxStringBytes),
		cmp.Or(l.MaxSequenceLength, defaultMaxSequenceLength),
		cmp.Or(l.MaxRecordsTotal, defaultMaxRecordsTotal),
	)
}

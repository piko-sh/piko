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
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/persistence/persistence_schema/wal_records_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

// FrameLimits bounds write-ahead log records.
//
// Non-positive limits use the defaults.
type FrameLimits struct {
	// TaskData bounds the depth and values of each task payload, result and rerun payload.
	TaskData orchestrator_domain.TaskDataCodec

	// MaxRecordBytes limits the size of an artefact or task record.
	MaxRecordBytes int64
}

var (
	// artefactRecordDefault holds the limits registered for artefact records.
	artefactRecordDefault = pwkframe.NewRootDefault(wal_records_pwk.SetArtefactRecordDefaultLimits,
		func() *wire.VerifyLimits { return artefactRecordLimits(FrameLimits{}) })

	// taskRecordDefault holds the limits registered for task records.
	taskRecordDefault = pwkframe.NewRootDefault(wal_records_pwk.SetTaskRecordDefaultLimits,
		func() *wire.VerifyLimits { return taskRecordLimits(FrameLimits{}) })
)

// ConfigureFrameLimits sets the verification limits for write-ahead log records.
//
// Writers and readers require valid checksums and use the same limits.
//
// Takes limits (FrameLimits) which sets the record size and task data limits.
func ConfigureFrameLimits(limits FrameLimits) {
	artefactRecordDefault.Set(artefactRecordLimits(limits))
	taskRecordDefault.Set(taskRecordLimits(limits))
}

// ArtefactRecordFrameLimits copies the registered artefact record limits.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func ArtefactRecordFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return artefactRecordDefault.Limits(options...)
}

// TaskRecordFrameLimits copies the registered task record limits.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TaskRecordFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return taskRecordDefault.Limits(options...)
}

// artefactRecordLimits returns the verification limits of artefact records.
//
// Takes limits (FrameLimits) which sets the record size limit.
//
// Returns *wire.VerifyLimits which bounds the record and requires its checksum.
func artefactRecordLimits(limits FrameLimits) *wire.VerifyLimits {
	return pwkframe.PersistedLimits(wire.WithMaxBytes(recordBytes(limits)))
}

// taskRecordLimits computes the size, depth and record count limits for a task frame.
//
// Takes limits (FrameLimits) which sets the record size and task data limits.
//
// Returns *wire.VerifyLimits which bounds the record and requires its checksum.
func taskRecordLimits(limits FrameLimits) *wire.VerifyLimits {
	return pwkframe.PersistedLimits(
		wire.WithMaxBytes(recordBytes(limits)),
		wire.WithMaxDepth(max(limits.TaskData.FrameDepth(), taskRecordDepth)),
		wire.WithMaxRecordsTotal(limits.TaskData.FrameRecords()*taskValueFields+taskRecordAllowance),
	)
}

// recordBytes returns the record size limit, or the default when it is not set.
//
// Takes limits (FrameLimits) which may set the record size limit.
//
// Returns uint64 which is the limit.
func recordBytes(limits FrameLimits) uint64 {
	return safeconv.Int64ToUint64(cmp.Or(max(limits.MaxRecordBytes, 0), DefaultMaxRecordBytes))
}

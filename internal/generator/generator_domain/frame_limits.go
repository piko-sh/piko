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

package generator_domain

import (
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

// FrameLimits bounds the generation state frames persisted under dist.
//
// They are the most any reader accepts. Page output reuse and the commit journal can
// apply tighter bounds of their own.
type FrameLimits struct {
	// MaxJournalBytes bounds the size of a commit journal frame. Zero or negative uses the
	// default, DefaultMaxJournalBytes.
	MaxJournalBytes int64

	// MaxPageOutputRecords bounds the records of a page output ledger frame. Zero or
	// negative uses the default, DefaultMaxPageOutputRecords.
	MaxPageOutputRecords int

	// MaxJournalEntries bounds the entries of a commit journal frame. Zero or negative uses
	// the default, DefaultMaxJournalEntries.
	MaxJournalEntries int
}

var (
	// pageOutputLedgerDefault holds the limits registered for page output ledger frames.
	pageOutputLedgerDefault = pwkframe.NewRootDefault(generation_state_pwk.SetPageOutputLedgerDefaultLimits,
		func() *wire.VerifyLimits { return pageOutputLedgerLimits(FrameLimits{}) })

	// commitJournalDefault holds the limits registered for commit journal frames.
	commitJournalDefault = pwkframe.NewRootDefault(generation_state_pwk.SetCommitJournalDefaultLimits,
		func() *wire.VerifyLimits { return commitJournalLimits(FrameLimits{}) })

	// generationRecordDefault holds the limits registered for generation record frames.
	generationRecordDefault = pwkframe.NewRootDefault(generation_state_pwk.SetGenerationRecordDefaultLimits,
		generationRecordLimits)
)

// ConfigureFrameLimits registers the verification limits of every generation state frame
// root.
//
// Every frame needs a valid checksum. Readers and writers then share the limits, so a
// frame that could not be read back is never written. The default limits apply on first
// use when nothing calls it.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
func ConfigureFrameLimits(limits FrameLimits) {
	pageOutputLedgerDefault.Set(pageOutputLedgerLimits(limits))
	commitJournalDefault.Set(commitJournalLimits(limits))
	generationRecordDefault.Set(generationRecordLimits())
}

// PageOutputLedgerFrameLimits returns a copy of the limits registered for page output
// ledger frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func PageOutputLedgerFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pageOutputLedgerDefault.Limits(options...)
}

// CommitJournalFrameLimits returns a copy of the limits registered for commit journal
// frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func CommitJournalFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return commitJournalDefault.Limits(options...)
}

// GenerationRecordFrameLimits returns a copy of the limits registered for generation
// record frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func GenerationRecordFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return generationRecordDefault.Limits(options...)
}

// pageOutputLedgerLimits returns the verification limits of page output ledger frames.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
//
// Returns *wire.VerifyLimits which requires a checksum and bounds the records and paths.
func pageOutputLedgerLimits(limits FrameLimits) *wire.VerifyLimits {
	maxRecords := cmp.Or(max(limits.MaxPageOutputRecords, 0), DefaultMaxPageOutputRecords)
	return pwkframe.PersistedLimits(
		wire.WithMaxSliceLength(safeconv.IntToUint32(maxRecords)),
		wire.WithMaxStringBytes(maxPageOutputPathLength),
	)
}

// commitJournalLimits returns the verification limits of commit journal frames.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
//
// Returns *wire.VerifyLimits which requires a checksum and bounds the frame, entries and
// paths.
func commitJournalLimits(limits FrameLimits) *wire.VerifyLimits {
	maxEntries := cmp.Or(max(limits.MaxJournalEntries, 0), DefaultMaxJournalEntries)
	maxJournalBytes := cmp.Or(max(limits.MaxJournalBytes, 0), DefaultMaxJournalBytes)
	return pwkframe.PersistedLimits(
		wire.WithMaxBytes(safeconv.Int64ToUint64(maxJournalBytes)),
		wire.WithMaxSliceLength(safeconv.IntToUint32(maxEntries)),
		wire.WithMaxStringBytes(maxPageOutputPathLength),
	)
}

// generationRecordLimits returns the verification limits of generation record frames.
//
// Returns *wire.VerifyLimits which requires a checksum and bounds the frame size.
func generationRecordLimits() *wire.VerifyLimits {
	return pwkframe.PersistedLimits(wire.WithMaxBytes(generationRecordLimit))
}

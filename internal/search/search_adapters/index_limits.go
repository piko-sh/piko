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

// This project stands against fascism, authoritarianism, and all
// forms of oppression. We built this to empower people, not to
// enable those who would strip others of their rights and dignity.

package search_adapters

import (
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
	"piko.sh/safeconv"
)

const (
	// defaultIndexMaxBytes is the largest search index accepted by default, 512 MiB.
	defaultIndexMaxBytes int64 = 512 << 20

	// defaultIndexMaxRecords limits the combined count of records and posting elements in
	// one index by default.
	defaultIndexMaxRecords int64 = 64_000_000

	// defaultIndexMaxStrings limits the number of strings in one index by default.
	defaultIndexMaxStrings = 16_000_000

	// defaultMaxPrefixTerms bounds memory use for short prefixes in large vocabularies.
	defaultMaxPrefixTerms = 1000
)

var (
	// searchIndexDefault holds the limits registered for search index frames.
	searchIndexDefault = pwkframe.NewRootDefault(search_index_pwk.SetSearchIndexDefaultLimits,
		FrameLimits{}.verifyLimits)
)

// FrameLimits bounds the search indexes that readers accept and encoders produce.
//
// Zero or negative fields use the defaults.
type FrameLimits struct {
	// MaxIndexBytes limits the encoded index size to 512 MiB by default.
	MaxIndexBytes int64

	// MaxRecords limits the combined count of records and posting elements in one index.
	MaxRecords int64

	// MaxStrings limits the number of strings in one index.
	MaxStrings int

	// MaxPrefixTerms limits a prefix search to 1,000 terms by default.
	MaxPrefixTerms int
}

// normalised replaces zero or negative fields with the defaults.
//
// Returns FrameLimits which has every field set.
func (l FrameLimits) normalised() FrameLimits {
	if l.MaxIndexBytes <= 0 {
		l.MaxIndexBytes = defaultIndexMaxBytes
	}
	if l.MaxRecords <= 0 {
		l.MaxRecords = defaultIndexMaxRecords
	}
	if l.MaxStrings <= 0 {
		l.MaxStrings = defaultIndexMaxStrings
	}
	if l.MaxPrefixTerms <= 0 {
		l.MaxPrefixTerms = defaultMaxPrefixTerms
	}
	return l
}

// sizeOptions converts the size limits into Periwinkle verification options.
//
// Returns []wire.VerifyOption which sets the byte, record and string limits.
func (l FrameLimits) sizeOptions() []wire.VerifyOption {
	normalised := l.normalised()
	return []wire.VerifyOption{
		wire.WithMaxBytes(safeconv.Int64ToUint64(normalised.MaxIndexBytes)),
		wire.WithMaxRecordsTotal(safeconv.Int64ToUint64(normalised.MaxRecords)),
		wire.WithMaxStrings(safeconv.IntToUint32(normalised.MaxStrings)),
	}
}

// verifyLimits builds Periwinkle verification limits that require a valid checksum and
// matching schema.
//
// Returns *wire.VerifyLimits which holds the limits, with zero or negative fields at
// their defaults.
func (l FrameLimits) verifyLimits() *wire.VerifyLimits {
	return pwkframe.BuildOutputLimits(l.sizeOptions()...)
}

// InspectionVerifyLimits returns the reader's default size limits without requiring a
// checksum or matching schema, so tools can inspect index files from other builds.
//
// Returns *wire.VerifyLimits which holds the default limits.
func InspectionVerifyLimits() *wire.VerifyLimits {
	return pwkframe.EmbeddedLimits(FrameLimits{}.sizeOptions()...)
}

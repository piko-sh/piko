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

package coordinator_domain

import (
	"sync/atomic"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// buildStatsCounters counts one build's work on its snapshot.
type buildStatsCounters struct {
	// walks counts project walks.
	walks atomic.Int64

	// reads counts reader calls.
	reads atomic.Int64

	// hashed counts hashed file contents.
	hashed atomic.Int64

	// compared counts cached component files compared with the snapshot.
	compared atomic.Int64

	// universeFingerprints counts computed type universe keys.
	universeFingerprints atomic.Int64

	// tier1Hits counts introspection cache hits.
	tier1Hits atomic.Int64

	// tier1Misses counts introspection cache misses.
	tier1Misses atomic.Int64

	// tier2Hits counts annotation cache hits.
	tier2Hits atomic.Int64

	// tier2Misses counts annotation cache misses.
	tier2Misses atomic.Int64
}

// snapshot returns the counters as build stats.
//
// Returns coordinator_dto.BuildStats which holds the counts.
func (c *buildStatsCounters) snapshot() coordinator_dto.BuildStats {
	return coordinator_dto.BuildStats{
		FilesWalked:              int(c.walks.Load()),
		FilesRead:                int(c.reads.Load()),
		FilesHashed:              int(c.hashed.Load()),
		FilesCompared:            int(c.compared.Load()),
		UniverseFingerprintCalls: int(c.universeFingerprints.Load()),
		Tier1Hit:                 int(c.tier1Hits.Load()),
		Tier1Miss:                int(c.tier1Misses.Load()),
		Tier2Hit:                 int(c.tier2Hits.Load()),
		Tier2Miss:                int(c.tier2Misses.Load()),
	}
}

// statsOf returns a build's counters on its snapshot.
//
// Takes snapshot (*sourceSnapshot) which is the build's snapshot, or nil.
//
// Returns *buildStatsCounters which is a discarded set without a snapshot.
func statsOf(snapshot *sourceSnapshot) *buildStatsCounters {
	if snapshot == nil {
		return &buildStatsCounters{}
	}
	return &snapshot.stats
}

// reportBuildStats delivers a finished build's stats to the request's sink.
//
// Takes snapshot (*sourceSnapshot) which carries the build's counters.
// Takes request (*coordinator_dto.BuildRequest) which may carry a stats sink.
func reportBuildStats(snapshot *sourceSnapshot, request *coordinator_dto.BuildRequest) {
	if request == nil || request.StatsSink == nil {
		return
	}
	request.StatsSink(statsOf(snapshot).snapshot())
}

// recordTier1Outcome counts an introspection cache lookup.
//
// Takes snapshot (*sourceSnapshot) which carries the build's counters.
// Takes hit (bool) which is true when the build takes the fast path.
func recordTier1Outcome(snapshot *sourceSnapshot, hit bool) {
	if hit {
		statsOf(snapshot).tier1Hits.Add(1)
		return
	}
	statsOf(snapshot).tier1Misses.Add(1)
}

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
	"cmp"
	"runtime/debug"
	"strings"
)

const (
	// unversionedReleaseID is the release identifier stamped on build variants when a build
	// carries neither an explicit WithReleaseID override nor a VCS revision.
	unversionedReleaseID = "unversioned"

	// dirtyReleaseSuffix is added to a release identifier derived from a VCS revision when
	// the build had uncommitted changes, so it does not share an id with the clean build.
	dirtyReleaseSuffix = "-dirty"

	// vcsModifiedTrue is the vcs.modified build setting value for a tree with uncommitted
	// changes.
	vcsModifiedTrue = "true"
)

// buildReleaseIdentity returns the release identifier and full build hash.
//
// Takes override (string) which is the explicit release identifier, or empty for none.
//
// Returns release which is the resolved release identifier.
// Returns hash which is the full build hash.
func buildReleaseIdentity(override string) (release, hash string) {
	if info, ok := debug.ReadBuildInfo(); ok {
		hash = appBuildHashFromBuildInfo(info)
	}
	return releaseIDFromBuildHash(override, hash), hash
}

// releaseIDFromBuildHash returns the release identifier for an override and build hash.
//
// Without an override, the id is the VCS revision, with dirtyReleaseSuffix added when the
// build had uncommitted changes.
//
// Takes override (string) which is the explicit release identifier, or empty for none.
// Takes hash (string) which is the "<vcs.revision>:<vcs.modified>" build hash, or empty.
//
// Returns string which is the override, the derived id, or unversionedReleaseID.
func releaseIDFromBuildHash(override, hash string) string {
	if override != "" {
		return override
	}
	revision, modified, _ := strings.Cut(hash, ":")
	if revision != "" && modified == vcsModifiedTrue {
		revision += dirtyReleaseSuffix
	}
	return cmp.Or(revision, unversionedReleaseID)
}

// appBuildHashFromBuildInfo returns "<vcs.revision>:<vcs.modified>" from the build
// settings, or "" when no VCS stamp is available (e.g. a bare `go build` of an untracked
// tree).
//
// Equal hashes mean an identical build.
//
// Takes info (*debug.BuildInfo) which is the build info to inspect.
//
// Returns string which is the build hash, or empty when no VCS stamp is present.
func appBuildHashFromBuildInfo(info *debug.BuildInfo) string {
	var revision, modified string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value
		}
	}
	if revision == "" {
		return ""
	}
	return revision + ":" + modified
}

// BuildRelease returns the release this container stamps on its build variants: the
// WithReleaseID override when one was given, else the build's VCS revision, else
// "unversioned".
//
// Returns string which is the resolved release identifier.
func (c *Container) BuildRelease() string {
	release, _ := buildReleaseIdentity(c.releaseIDOverride)
	return release
}

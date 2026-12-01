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
	"context"
	"errors"
	"io/fs"
	"strconv"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	// assetIdentityMissing is the identity of an asset file that does not exist.
	assetIdentityMissing = "missing"

	// assetIdentityPresentPrefix starts the identity of an asset file that exists.
	assetIdentityPresentPrefix = "present:"
)

// assetIdentitiesOf identifies the static asset files a component's annotation checked,
// as they are now.
//
// Takes componentResult (*annotator_dto.AnnotationResult) which lists the checks.
//
// Returns map[string]string which maps asset paths to identities.
// Returns bool which is false when a check found an unreadable file, an asset cannot be
// identified now, or an asset no longer matches what its check found. The result then
// rests on a file system state that cannot be verified later and must not be cached.
func (s *coordinatorService) assetIdentitiesOf(ctx context.Context, componentResult *annotator_dto.AnnotationResult) (map[string]string, bool) {
	identities := make(map[string]string, len(componentResult.CheckedAssets))
	for _, check := range componentResult.CheckedAssets {
		if check.State == annotator_dto.AssetUnreadable {
			return nil, false
		}
		identity, state := s.assetIdentity(ctx, check.Path)
		if state != check.State {
			return nil, false
		}
		identities[check.Path] = identity
	}
	return identities, true
}

// assetsUnchanged reports whether every asset file an entry was annotated against still
// has the identity it had then.
//
// Takes identities (map[string]string) which maps asset paths to their identities.
//
// Returns bool which is false when any asset appeared, disappeared, changed or cannot be
// identified.
func (s *coordinatorService) assetsUnchanged(ctx context.Context, identities map[string]string) bool {
	for path, identity := range identities {
		current, state := s.assetIdentity(ctx, path)
		if state == annotator_dto.AssetUnreadable || current != identity {
			return false
		}
	}
	return true
}

// assetIdentity reports whether an asset exists and records its size and, when the reader
// knows it, its modification time. A file held in memory has no modification time.
//
// Takes path (string) which is the asset file.
//
// Returns string which is the identity, or empty when the file cannot be identified.
// Returns annotator_dto.AssetCheckState which says whether the file exists, is missing or
// cannot be identified.
func (s *coordinatorService) assetIdentity(ctx context.Context, path string) (string, annotator_dto.AssetCheckState) {
	if s.fsReader == nil {
		return "", annotator_dto.AssetUnreadable
	}
	info, err := s.fsReader.StatFile(ctx, path)
	if err != nil {
		return assetErrorIdentity(err)
	}
	if !info.Mode().IsRegular() {
		return "", annotator_dto.AssetUnreadable
	}
	identity := assetIdentityPresentPrefix + strconv.FormatInt(info.Size(), 10)
	if modTime := info.ModTime(); !modTime.IsZero() {
		identity += ":" + strconv.FormatInt(modTime.UnixNano(), 10)
	}
	return identity, annotator_dto.AssetPresent
}

// assetErrorIdentity classifies the error of identifying an asset file.
//
// Takes err (error) which is the stat or read error.
//
// Returns string which is the missing identity, or empty.
// Returns annotator_dto.AssetCheckState which is AssetMissing when the file does not
// exist and AssetUnreadable otherwise.
func assetErrorIdentity(err error) (string, annotator_dto.AssetCheckState) {
	if errors.Is(err, fs.ErrNotExist) {
		return assetIdentityMissing, annotator_dto.AssetMissing
	}
	return "", annotator_dto.AssetUnreadable
}

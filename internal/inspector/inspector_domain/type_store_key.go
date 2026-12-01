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

package inspector_domain

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// typeStoreKey identifies external package encodings by module root, module name and
// external universe fingerprint. Local replacement source edits leave this key unchanged.
//
// Takes config (inspector_dto.Config) which supplies the module root and module name.
// Takes externalFingerprint (string) which is the fingerprint of the external universe.
//
// Returns string which is the store key.
func typeStoreKey(config inspector_dto.Config, externalFingerprint string) string {
	hasher := xxhash.New()
	_, _ = hasher.WriteString("root\x1f" + config.BaseDir + "\x1e")
	_, _ = hasher.WriteString("module\x1f" + config.ModuleName + "\x1e")
	_, _ = hasher.WriteString("external\x1f" + externalFingerprint + "\x1e")
	return hex.EncodeToString(hasher.Sum(nil))
}

// storeKeyFor computes the store key for a build's configuration through the shared
// fingerprinter.
//
// Takes config (inspector_dto.Config) which is the build's loader configuration.
//
// Returns string which is the store key.
// Returns []string which lists the module's local replacement targets in a shared,
// read-only slice.
// Returns error when the external universe fingerprint cannot be computed.
func (m *TypeBuilder) storeKeyFor(ctx context.Context, config inspector_dto.Config) (string, []string, error) {
	externalFingerprint, replaceTargets, err := m.fingerprinter.externalKey(ctx, config)
	if err != nil {
		return "", nil, fmt.Errorf("computing the external type universe key: %w", err)
	}
	return typeStoreKey(config, externalFingerprint), replaceTargets, nil
}

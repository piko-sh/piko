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
	"fmt"
	"hash"
)

const (
	// encoderVersion identifies the TypeData encoding accepted by the persisted cache.
	encoderVersion = 5
)

// hashEncoderVersion writes the encoder version into a key.
//
// Takes hasher (hash.Hash) which receives the version.
//
// Returns error when writing to the hasher fails.
func hashEncoderVersion(hasher hash.Hash) error {
	if _, err := fmt.Fprintf(hasher, "encoder-version=%d\x1f", encoderVersion); err != nil {
		return fmt.Errorf("writing the encoder version to hasher: %w", err)
	}
	return nil
}

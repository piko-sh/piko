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
	"strconv"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// hashLoaderConfig hashes the loader's target platform, loader kind and type-error
// policy.
//
// Takes hasher (hash.Hash) which receives the settings.
// Takes config (inspector_dto.Config) which provides them.
//
// Returns error when writing to the hasher fails.
func hashLoaderConfig(hasher hash.Hash, config inspector_dto.Config) error {
	for _, value := range []string{
		"GOOS=" + config.GOOS,
		"GOARCH=" + config.GOARCH,
		"TolerateTypeErrors=" + strconv.FormatBool(config.TolerateTypeErrors),
		"UseStandardLoader=" + strconv.FormatBool(config.UseStandardLoader),
	} {
		if _, err := hasher.Write([]byte(value)); err != nil {
			return fmt.Errorf("writing loader setting to hasher: %w", err)
		}
	}
	return nil
}

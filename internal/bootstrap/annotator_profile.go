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
	"log/slog"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_dto"
)

// annotatorProfile configures compiled template annotation from the server settings.
//
// Returns annotator_domain.AnnotatorProfile which is the default profile.
func (c *Container) annotatorProfile() annotator_domain.AnnotatorProfile {
	enableDebugLogFiles := config.CompilerEnableDebugLogFiles
	if c.compilerDebugLogsEnabled != nil {
		enableDebugLogFiles = *c.compilerDebugLogsEnabled
	}
	return annotator_domain.DefaultAnnotatorProfile(
		logger_dto.ParseLogLevel(config.CompilerDefaultLogLevel, slog.LevelWarn),
		enableDebugLogFiles,
		config.CompilerDebugLogDir,
	)
}

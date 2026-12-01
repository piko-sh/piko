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

package annotator_domain

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// reparseMutableComponentData reparses a template edit using the cached Go script
// analysis.
//
// The refresh keeps the graph classification and accepts the edit only if the inputs to
// type introspection still match.
//
// Takes cached (*annotator_dto.ParsedComponent) which supplies the original script
// analysis and remains unchanged.
// Takes fileData ([]byte) which is the component file's current content.
//
// Returns *annotator_dto.ParsedComponent which holds the refreshed template and shared
// cached script data.
// Returns error when parsing yields no component or introspection inputs differ. The
// latter error wraps ErrIntrospectionStale.
func reparseMutableComponentData(
	ctx context.Context,
	cached *annotator_dto.ParsedComponent,
	fileData []byte,
) (*annotator_dto.ParsedComponent, error) {
	sourcePath := cached.SourcePath
	fresh, _, err := parsePK(ctx, fileData, sourcePath, &knownScript{script: cached.Script, pikoImports: cached.PikoImports})
	if fresh == nil {
		return nil, fmt.Errorf("failed to parse SFC for '%s': %w", sourcePath, err)
	}
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn("Parse error during refresh (will be caught in annotation phase)",
			logger_domain.String(logKeyPath, sourcePath),
			logger_domain.Error(err))
	}

	graftIntrospectionOwnedFields(fresh, cached)
	if err := admitRefresh(cached, fresh); err != nil {
		return nil, err
	}
	return fresh, nil
}

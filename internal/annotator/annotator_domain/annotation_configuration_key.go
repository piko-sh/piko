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
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"
	"piko.sh/json"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// configurationKeyFieldSeparator separates the fields hashed into a configuration key.
	configurationKeyFieldSeparator = "\x1f"
)

// AnnotationConfigurationKey hashes the service settings that affect annotation.
//
// The key covers paths, assets, translation keys, CSS settings, in-memory mode and
// registered component tags. Services with the same key can share persisted results for
// the same inputs.
//
// Returns string which is the key.
// Returns bool which is false when a configuration cannot be encoded, which is logged.
// Such a service must not share persisted results.
func (s *AnnotatorService) AnnotationConfigurationKey(ctx context.Context) (string, bool) {
	ctx, l := logger_domain.From(ctx, log)
	paths, err := json.ConfigStd.Marshal(s.pathsConfig)
	if err != nil {
		l.Warn(ctx, "Cannot encode the paths configuration; annotation results will not be shared",
			logger_domain.Error(err))
		return "", false
	}
	assets, err := json.ConfigStd.Marshal(s.assetsConfig)
	if err != nil {
		l.Warn(ctx, "Cannot encode the assets configuration; annotation results will not be shared",
			logger_domain.Error(err))
		return "", false
	}
	hasher := xxhash.New()
	for _, field := range []string{
		"paths", string(paths),
		"assets", string(assets),
		"translations", strings.Join(slices.Sorted(maps.Keys(s.globalTranslationKeys)), "\n"),
		"css", s.cssProcessor.SettingsKey(),
		"in-memory", strconv.FormatBool(s.inMemoryMode),
		"tags", strings.Join(registeredTagsOf(s.componentRegistry), "\n"),
	} {
		_, _ = hasher.WriteString(field)
		_, _ = hasher.WriteString(configurationKeyFieldSeparator)
	}
	return fmt.Sprintf("%016x", hasher.Sum64()), true
}

// registeredTagsOf lists a registry's component tags, lower-cased and sorted.
//
// Takes registry (ComponentRegistryPort) which may be nil, in which case custom tags are
// recognised by their hyphen and no tag is listed.
//
// Returns []string which holds the tags.
func registeredTagsOf(registry ComponentRegistryPort) []string {
	if registry == nil {
		return []string{"<no registry>"}
	}
	definitions := registry.All()
	tags := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		tags = append(tags, strings.ToLower(definition.TagName))
	}
	slices.Sort(tags)
	return slices.Compact(tags)
}

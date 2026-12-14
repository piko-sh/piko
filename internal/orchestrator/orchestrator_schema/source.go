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

package orchestrator_schema

import (
	"embed"

	"piko.sh/piko/internal/pwkschema"
)

const (
	// taskConfigDirectory holds the revisions of the task config lineage.
	taskConfigDirectory = "task_config"

	// taskDataDirectory holds the revisions of the orchestrator task lineage.
	taskDataDirectory = "task_data"
)

var (
	// taskConfigRevisions holds the task config lineage revisions.
	//
	//go:embed task_config/*.pwk
	taskConfigRevisions embed.FS

	// taskDataRevisions holds the orchestrator task lineage revisions.
	//
	//go:embed task_data/*.pwk
	taskDataRevisions embed.FS
)

// TaskConfigRevisions returns the text of each task config lineage revision keyed by its
// file name, such as v1_init.pwk, so tools can parse the schema at run time.
//
// Returns map[string]string which maps revision file names to their text.
// Returns error when the embedded revisions cannot be read.
func TaskConfigRevisions() (map[string]string, error) {
	return pwkschema.ReadRevisions(taskConfigRevisions, taskConfigDirectory)
}

// TaskDataRevisions returns the text of each orchestrator task lineage revision keyed by
// its file name, such as v1_init.pwk, so tools can parse the schema at run time.
//
// Returns map[string]string which maps revision file names to their text.
// Returns error when the embedded revisions cannot be read.
func TaskDataRevisions() (map[string]string, error) {
	return pwkschema.ReadRevisions(taskDataRevisions, taskDataDirectory)
}

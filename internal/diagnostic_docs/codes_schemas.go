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

package diagnostic_docs

import (
	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

var (
	// schemaCodes explains the S0xx diagnostics for schema discovery, validation and
	// generation.
	schemaCodes = []Entry{
		{
			Code: schemagen_dto.CodeLayoutAmbiguous, Name: "LayoutAmbiguous", Family: FamilySchemas,
			Title:      "Schema files do not form one package",
			Severities: []Severity{SeverityError},
			Summary:    "Several schemas in one directory do not form a lineage.",
			Detail: "Each subdirectory of schemas/ generates one package. Piko skips a directory that " +
				"mixes numbered revisions with other schemas or contains several unversioned " +
				"schemas.",
			Example: nil,
			Fix: "Move unrelated schemas into separate directories or to the top of schemas/. For " +
				"revisions of one schema, use names such as v1_initial.pwk and v2_title.pwk.",
			Unused: false,
		},
		{
			Code: schemagen_dto.CodePackageConflict, Name: "PackageConflict", Family: FamilySchemas,
			Title:      "Two schemas generate into one directory",
			Severities: []Severity{SeverityError},
			Summary:    "A top-level schema and a directory both define the same package.",
			Detail: "For example, schemas/order.pwk generates into schemas/order/. If that directory " +
				"contains another schema, Piko skips both inputs.",
			Example: nil,
			Fix:     "Rename the file or directory so each package has a distinct output path.",
			Unused:  false,
		},
		{
			Code: schemagen_dto.CodeInvalidRevision, Name: "InvalidRevision", Family: FamilySchemas,
			Title:      "Lineage revisions are not valid",
			Severities: []Severity{SeverityError},
			Summary:    "A lineage has a duplicate or missing revision number.",
			Detail: "Revision numbers must be consecutive. For example, v1_initial.pwk and " +
				"v3_owner.pwk leave a gap at v2.",
			Example: nil,
			Fix:     "Restore missing revisions and give each new revision the next unused number.",
			Unused:  false,
		},
		{
			Code: schemagen_dto.CodeSnapshotInvalid, Name: "SnapshotInvalid", Family: FamilySchemas,
			Title:      "Compatibility snapshot cannot be used",
			Severities: []Severity{SeverityError, SeverityWarning},
			Summary:    "Piko cannot check the schema against .periwinkle-snapshot.pwk.",
			Detail: "The snapshot may be too large, malformed or unsuitable for comparison. By " +
				"default, generation and builds fail. The development server warns and keeps the " +
				"snapshot.",
			Example: nil,
			Fix: "Restore the snapshot from version control. If the schema has never been " +
				"published, delete the invalid snapshot and generate again.",
			Unused: false,
		},
		{
			Code: schemagen_dto.CodeBreakingChange, Name: "BreakingChange", Family: FamilySchemas,
			Title:      "Schema change breaks the wire format",
			Severities: []Severity{SeverityError, SeverityWarning},
			Summary:    "Stored frames may no longer open with the changed schema.",
			Detail: "The preceding Periwinkle codes identify the breaking changes. For example, P087 " +
				"reports a deleted field. By default, generation and builds stop. The development " +
				"server warns and regenerates the package without updating the snapshot.",
			Example: nil,
			Fix: "Keep the published schema and add a new lineage revision. If no stored frames " +
				"need the old format, run 'piko generate schemas --accept-breaking' to update the " +
				"snapshot.",
			Unused: false,
		},
		{
			Code: schemagen_dto.CodeLimitExceeded, Name: "LimitExceeded", Family: FamilySchemas,
			Title:      "Schema limit reached",
			Severities: []Severity{SeverityError},
			Summary:    "The project exceeds a schema generation limit.",
			Detail: "The message identifies the limit on input size, file count, packages, revisions " +
				"or directory traversal.",
			Example: nil,
			Fix:     "Reduce the input or raise the reported limit with piko.WithSchemaGeneration.",
			Unused:  false,
		},
		{
			Code: schemagen_dto.CodeSchemaInvalid, Name: "SchemaInvalid", Family: FamilySchemas,
			Title:      "Schema cannot be read",
			Severities: []Severity{SeverityError},
			Summary:    "Piko cannot read or resolve a schema.",
			Detail: "The file may be inaccessible or a symbolic link may point outside the schema " +
				"directory.",
			Example: nil,
			Fix: "Check that the path leads to a readable, regular .pwk file inside the schema " +
				"directory.",
			Unused: false,
		},
		{
			Code: schemagen_dto.CodeGenerateFailed, Name: "GenerateFailed", Family: FamilySchemas,
			Title:      "Go code could not be generated",
			Severities: []Severity{SeverityError},
			Summary:    "Periwinkle failed to generate a Go package.",
			Detail: "The generated code may exceed the output limit or the selected options may " +
				"conflict. The previous generated files remain in place.",
			Example: nil,
			Fix: "Check the reported cause and adjust the options or output limits in " +
				"piko.WithSchemaGeneration.",
			Unused: false,
		},
		{
			Code: schemagen_dto.CodeRevisionRemoved, Name: "RevisionRemoved", Family: FamilySchemas,
			Title:      "Published revision was removed",
			Severities: []Severity{SeverityError, SeverityWarning},
			Summary:    "The lineage ends before the revision recorded in the snapshot.",
			Detail: "The generated package would lose support for frames written with the removed " +
				"revision.",
			Example: nil,
			Fix: "Restore the revision file. If no stored frames need it, run 'piko generate " +
				"schemas --accept-breaking'.",
			Unused: false,
		},
		{
			Code: schemagen_dto.CodeInvalidPackagePath, Name: "InvalidPackagePath", Family: FamilySchemas,
			Title:      "Schema path is not a Go import path",
			Severities: []Severity{SeverityError},
			Summary:    "A file or directory name cannot appear in a Go import path.",
			Detail: "Each directory in the generated package path must be a valid Go import path " +
				"element. Spaces and most punctuation are invalid.",
			Example: nil,
			Fix:     "Rename the file or directory using letters, digits, '-', '.' or '_'.",
			Unused:  false,
		},
		{
			Code: schemagen_dto.CodeImportInRevision, Name: "ImportInRevision", Family: FamilySchemas,
			Title:      "Lineage revision imports a schema",
			Severities: []Severity{SeverityError},
			Summary:    "A lineage revision uses an import declaration.",
			Detail: "A published revision must never change, but an import would let an edit to a " +
				"shared file change it. Only single schemas can import shared files.",
			Example: nil,
			Fix:     "Copy the imported declarations into the revision file and remove the import.",
			Unused:  false,
		},
	}
)

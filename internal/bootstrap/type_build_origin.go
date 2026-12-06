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
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
)

// typeBuildOrigin selects type preparation for a build, development daemon or editor
// session.
type typeBuildOrigin uint8

const (
	// typeOriginBuild selects type preparation for one-shot builds.
	typeOriginBuild typeBuildOrigin = iota

	// typeOriginDev is a long-lived development daemon.
	typeOriginDev

	// typeOriginEditor is the language server.
	typeOriginEditor
)

// prepareFunc returns the type builder's named operation for the origin.
//
// Takes builder (*inspector_domain.TypeBuilder) which owns the operations.
//
// Returns annotator_domain.TypePrepareFunc which is the bound operation.
func (o typeBuildOrigin) prepareFunc(builder *inspector_domain.TypeBuilder) annotator_domain.TypePrepareFunc {
	if o == typeOriginBuild {
		return builder.PrepareForBuild
	}
	switch o {
	case typeOriginDev:
		return builder.PrepareForDev
	case typeOriginEditor:
		return builder.PrepareForEditor
	default:
		return builder.PrepareForBuild
	}
}

// UseEditorTypeBuilds makes the container's annotation prepare types with the language
// server's operation. Call it before any service is created.
func (c *Container) UseEditorTypeBuilds() {
	c.typeOrigin = typeOriginEditor
}

// useDevelopmentTypeBuilds makes the container's annotation prepare types with the
// development daemons' operation. Call it before any service is created.
func (c *Container) useDevelopmentTypeBuilds() {
	c.typeOrigin = typeOriginDev
}

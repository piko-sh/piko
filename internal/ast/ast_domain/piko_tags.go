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

package ast_domain

import (
	"strings"
)

const (
	// TagPikoA is the tag name of the piko:a element, a link resolved at render time.
	TagPikoA = "piko:a"

	// TagPikoSVG is the tag name of the piko:svg element, an inline SVG asset.
	TagPikoSVG = "piko:svg"

	// TagPikoImg is the tag name of the piko:img element, an image asset.
	TagPikoImg = "piko:img"

	// TagPikoVideo is the tag name of the piko:video element, a video asset.
	TagPikoVideo = "piko:video"

	// TagPikoPicture is the tag name of the piko:picture element, a responsive image asset.
	TagPikoPicture = "piko:picture"

	// TagPikoCaptcha is the tag name of the piko:captcha element, rendered by the configured
	// captcha provider.
	TagPikoCaptcha = "piko:captcha"
)

var (
	// responsiveImageAttributes holds the attributes that ask for responsive variants of a
	// piko:img or piko:picture.
	responsiveImageAttributes = [...]string{"sizes", "densities", "formats", "widths"}
)

// HasResponsiveImageAttribute reports whether an image element asks for responsive
// variants, which is when any of sizes, densities, formats or widths has a static value.
//
// The compiler and the annotator both use it to decide whether a src the asset pipeline
// cannot serve deserves a warning, so the two checks always agree.
//
// Takes node (*TemplateNode) which is the image element.
//
// Returns bool which is true when a responsive attribute is set.
func HasResponsiveImageAttribute(node *TemplateNode) bool {
	for i := range node.Attributes {
		attribute := &node.Attributes[i]
		if attribute.Value == "" {
			continue
		}
		for _, name := range responsiveImageAttributes {
			if strings.EqualFold(attribute.Name, name) {
				return true
			}
		}
	}
	return false
}

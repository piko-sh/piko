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

package render_domain

import (
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/svgasset"
)

// ComputeSymbolAndDefs builds the sprite symbol body and the hoisted definitions for an
// SVG asset using the shared svgasset package.
//
// Takes id (string) which specifies the symbol identifier.
// Takes parsedData (*ParsedSvgData) which provides the parsed SVG content.
//
// Returns symbol which is the formatted <symbol> element.
// Returns defs which holds the asset's hoisted definitions, or empty when none exist.
// Returns fellBack which is true when oversized or malformed content forced a verbatim
// copy. All outputs are zero when parsedData is nil.
func ComputeSymbolAndDefs(id string, parsedData *ParsedSvgData) (symbol string, defs string, fellBack bool) {
	if parsedData == nil {
		return "", "", false
	}

	result := svgasset.BuildSymbolAndDefs(id, &svgasset.ParsedSVG{
		InnerHTML:      parsedData.InnerHTML,
		ViewBox:        extractViewBox(parsedData.Attributes),
		Width:          "",
		Height:         "",
		RootAttributes: nil,
	})
	return result.Symbol, result.Defs, result.FellBack
}

// extractViewBox returns the viewBox attribute value from parsed SVG attributes.
//
// Takes attributes ([]ast_domain.HTMLAttribute) which hold the SVG element attributes.
//
// Returns string which is the viewBox value, or empty when absent.
func extractViewBox(attributes []ast_domain.HTMLAttribute) string {
	for index := range attributes {
		if attributes[index].Name == "viewBox" {
			return attributes[index].Value
		}
	}
	return ""
}

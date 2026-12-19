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

package testutil

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	// replacePrefixGroup captures the text before the module path.
	replacePrefixGroup = 1

	// replaceArrowGroup captures the module path, optional version and arrow.
	replaceArrowGroup = 2

	// replaceSuffixGroup captures the text after the target.
	replaceSuffixGroup = 3
)

var (
	// localReplacePattern matches Piko replacements in go.mod directives and blocks.
	localReplacePattern = regexp.MustCompile(`^(\s*(?:replace\s+)?)(piko\.sh/piko(?:\s+v\S+)?\s+=>\s+)\S+(.*)$`)
)

// PinLocalReplaces points a copied fixture's Piko replacements at the local checkout.
//
// The original replacement target must be a single token without spaces.
//
// Takes goModContent (string) which is the go.mod content to rewrite.
// Takes pikoRoot (string) which is the absolute path of the Piko checkout.
//
// Returns string which preserves versions, indentation and trailing comments.
func PinLocalReplaces(goModContent, pikoRoot string) string {
	target := quoteGoModPath(pikoRoot)
	lines := strings.Split(goModContent, "\n")
	for index, line := range lines {
		match := localReplacePattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		lines[index] = match[replacePrefixGroup] + match[replaceArrowGroup] + target + match[replaceSuffixGroup]
	}
	return strings.Join(lines, "\n")
}

// quoteGoModPath quotes a local path when it contains spaces, tabs or quotes.
//
// Takes pathValue (string) which is the filesystem path for a go.mod replace target.
//
// Returns string which is valid in a go.mod replace directive.
func quoteGoModPath(pathValue string) string {
	if strings.ContainsAny(pathValue, " \t\"`") {
		return strconv.Quote(pathValue)
	}
	return pathValue
}

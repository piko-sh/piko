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

package svgasset

import (
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// attributeNameClass is the HTML/SVG class attribute name.
	attributeNameClass = "class"

	// attributeNameSrc is the source attribute reserved by piko:svg elements.
	attributeNameSrc = "src"

	// attributeNamePikoSVG is the tag marker attribute reserved by piko:svg elements.
	attributeNamePikoSVG = "piko:svg"

	// useMarkupOverhead is the fixed byte count of <svg><use href="#"></use></svg>.
	useMarkupOverhead = 32

	// attributeFormatOverhead is the extra byte count of a leading space, equals sign, and
	// surrounding quotes for one formatted HTML attribute.
	attributeFormatOverhead = 4

	// inlineSeenClassCapacity is the stack-allocated capacity for deduplicating common small
	// class lists without allocating a map.
	inlineSeenClassCapacity = 8

	// mergedClassStackBufferSize is the stack buffer size for assembling merged classes.
	mergedClassStackBufferSize = 64
)

// classDeduplicator preserves the first occurrence of each CSS class across appends.
type classDeduplicator struct {
	// overflow holds seen tokens once inline reaches capacity.
	overflow map[string]struct{}

	// inline stores the first distinct classes without allocating a map.
	inline [inlineSeenClassCapacity]string

	// inlineCount is the number of valid entries in inline.
	inlineCount int

	// hasOutput reports whether at least one class token has been written.
	hasOutput bool
}

// appendValue appends unique whitespace-separated class tokens from classValue to
// destination in first-seen order.
//
// Takes destination ([]byte) which receives the appended bytes.
// Takes classValue (string) which contains whitespace-separated class names.
//
// Returns []byte which contains destination followed by any unseen classes.
func (deduplicator *classDeduplicator) appendValue(destination []byte, classValue string) []byte {
	if classValue == "" {
		return destination
	}
	for token := range strings.FieldsSeq(classValue) {
		if deduplicator.seen(token) {
			continue
		}
		if deduplicator.hasOutput {
			destination = append(destination, ' ')
		}
		destination = append(destination, token...)
		deduplicator.hasOutput = true
	}
	return destination
}

// seen records a class token and reports whether it was already present.
//
// Takes token (string) which is the class name to check.
//
// Returns bool which is true when token was already seen.
func (deduplicator *classDeduplicator) seen(token string) bool {
	if deduplicator.overflow != nil {
		if _, exists := deduplicator.overflow[token]; exists {
			return true
		}
		deduplicator.overflow[token] = struct{}{}
		return false
	}
	for index := range deduplicator.inlineCount {
		if deduplicator.inline[index] == token {
			return true
		}
	}
	if deduplicator.inlineCount < len(deduplicator.inline) {
		deduplicator.inline[deduplicator.inlineCount] = token
		deduplicator.inlineCount++
		return false
	}
	deduplicator.overflow = make(map[string]struct{}, len(deduplicator.inline)*2)
	for _, existing := range deduplicator.inline {
		deduplicator.overflow[existing] = struct{}{}
	}
	deduplicator.overflow[token] = struct{}{}
	return false
}

// MergeSVGAttributes emits merged classes first, then root attributes without overrides,
// then user attributes other than src and piko:svg.
//
// Takes rootAttributes ([]Attr) which come from the source SVG root.
// Takes userAttributes ([]Attr) which come from the piko:svg invocation.
//
// Returns []Attr which contains the merged attributes or is nil when empty.
func MergeSVGAttributes(rootAttributes []Attr, userAttributes []Attr) []Attr {
	merged := make([]Attr, 0, len(rootAttributes)+len(userAttributes))

	mergedClass := mergeClassValues(rootAttributes, userAttributes)
	if mergedClass != "" {
		merged = append(merged, Attr{Name: attributeNameClass, Value: mergedClass})
	}

	for _, attribute := range rootAttributes {
		if attribute.Name == attributeNameClass || hasUserAttrByName(userAttributes, attribute.Name) {
			continue
		}
		merged = append(merged, attribute)
	}

	for _, attribute := range userAttributes {
		if isSkippedUserAttr(attribute.Name) {
			continue
		}
		merged = append(merged, attribute)
	}

	if len(merged) == 0 {
		return nil
	}
	return merged
}

// appendMergedSVGAttributes appends merged root and user SVG attributes to destination in
// the exact format emitted by <piko:svg> rendering (each attribute prefixed by a space).
//
// Takes destination ([]byte) which receives the appended bytes.
// Takes rootAttributes ([]Attr) which come from the source SVG root.
// Takes userAttributes ([]Attr) which come from the piko:svg invocation.
//
// Returns []byte which contains destination followed by the formatted attributes.
func appendMergedSVGAttributes(destination []byte, rootAttributes []Attr, userAttributes []Attr) []byte {
	merged := MergeSVGAttributes(rootAttributes, userAttributes)
	if len(merged) == 0 {
		return destination
	}

	totalLength := 0
	for _, attribute := range merged {
		totalLength += attributeFormatOverhead + len(attribute.Name) + len(attribute.Value)
	}
	if cap(destination)-len(destination) < totalLength {
		grown := make([]byte, len(destination), len(destination)+totalLength)
		copy(grown, destination)
		destination = grown
	}

	for _, attribute := range merged {
		destination = append(destination, ' ')
		destination = append(destination, attribute.Name...)
		destination = append(destination, `="`...)
		destination = ast_domain.AppendHTMLEscaped(destination, attribute.Value)
		destination = append(destination, '"')
	}
	return destination
}

// FormatMergedSVGAttributes returns the formatted attribute string for merged root and
// user SVG attributes.
//
// Takes rootAttributes ([]Attr) which come from the source SVG root.
// Takes userAttributes ([]Attr) which come from the piko:svg invocation.
//
// Returns string which contains the space-prefixed attributes.
func FormatMergedSVGAttributes(rootAttributes []Attr, userAttributes []Attr) string {
	return string(appendMergedSVGAttributes(nil, rootAttributes, userAttributes))
}

// FormatUseMarkup builds the complete inline <svg ...><use href="#..."></use></svg>
// element for an artefact identifier and merged root and user attributes.
//
// Takes artefactID (string) which identifies the sprite symbol.
// Takes rootAttributes ([]Attr) which come from the source SVG root.
// Takes userAttributes ([]Attr) which come from the piko:svg invocation.
//
// Returns string which contains the inline SVG element.
func FormatUseMarkup(artefactID string, rootAttributes []Attr, userAttributes []Attr) string {
	mergedAttributes := FormatMergedSVGAttributes(rootAttributes, userAttributes)
	return FormatUseMarkupEscaped(FormatEscapedArtefactID(artefactID), mergedAttributes)
}

// FormatUseMarkupEscaped builds <svg><use href="#..."></use></svg> from a pre-escaped
// artefact identifier and a pre-formatted attribute string.
//
// Takes escapedArtefactID (string) which contains the HTML-escaped symbol identifier.
// Takes mergedAttributes (string) which contains formatted attributes with leading
// spaces.
//
// Returns string which contains the inline SVG element.
func FormatUseMarkupEscaped(escapedArtefactID string, mergedAttributes string) string {
	buffer := getBuffer()
	defer putBuffer(buffer)

	*buffer = slices.Grow(*buffer, useMarkupOverhead+len(mergedAttributes)+len(escapedArtefactID))
	*buffer = append(*buffer, "<svg"...)
	*buffer = append(*buffer, mergedAttributes...)
	*buffer = append(*buffer, `><use href="#`...)
	*buffer = append(*buffer, escapedArtefactID...)
	*buffer = append(*buffer, `"></use></svg>`...)
	return string(*buffer)
}

// deduplicateClasses returns space-separated unique CSS class tokens preserving their
// first-seen order.
//
// Takes classValue (string) which contains whitespace-separated class names.
//
// Returns string which lists unique classes in first-seen order.
func deduplicateClasses(classValue string) string {
	return string(AppendDeduplicatedClasses(nil, classValue))
}

// AppendDeduplicatedClasses appends space-separated unique CSS class tokens from
// classValue to destination in first-seen order.
//
// Takes destination ([]byte) which receives the appended bytes.
// Takes classValue (string) which contains whitespace-separated class names.
//
// Returns []byte which contains destination followed by the unique classes.
func AppendDeduplicatedClasses(destination []byte, classValue string) []byte {
	var deduplicator classDeduplicator
	return deduplicator.appendValue(destination, classValue)
}

// mergeClassValues gathers class values from rootAttributes then userAttributes and
// deduplicates class tokens in first-seen order.
//
// Takes rootAttributes ([]Attr) which come from the source SVG root.
// Takes userAttributes ([]Attr) which come from the piko:svg invocation.
//
// Returns string which lists merged classes in first-seen order.
func mergeClassValues(rootAttributes []Attr, userAttributes []Attr) string {
	var deduplicator classDeduplicator
	var stackBuffer [mergedClassStackBufferSize]byte
	result := stackBuffer[:0]

	for _, attribute := range rootAttributes {
		if attribute.Name == attributeNameClass && attribute.Value != "" {
			result = deduplicator.appendValue(result, attribute.Value)
		}
	}
	for _, attribute := range userAttributes {
		if attribute.Name == attributeNameClass && attribute.Value != "" {
			result = deduplicator.appendValue(result, attribute.Value)
		}
	}
	if len(result) == 0 {
		return ""
	}
	return string(result)
}

// hasUserAttrByName reports whether userAttributes defines an active user attribute named
// name, ignoring reserved src and piko:svg attributes.
//
// Takes userAttributes ([]Attr) which come from the piko:svg invocation.
// Takes name (string) which names the element or attribute to match.
//
// Returns bool which reports whether a user attribute overrides the name.
func hasUserAttrByName(userAttributes []Attr, name string) bool {
	for _, attribute := range userAttributes {
		if attribute.Name == attributeNameSrc || attribute.Name == attributeNamePikoSVG {
			continue
		}
		if attribute.Name == name {
			return true
		}
	}
	return false
}

// isSkippedUserAttr reports whether a user attribute is reserved or handled by class
// merging.
//
// Takes name (string) which names the element or attribute to match.
//
// Returns bool which reports whether the attribute is merged separately or reserved.
func isSkippedUserAttr(name string) bool {
	return name == attributeNameClass || name == attributeNameSrc || name == attributeNamePikoSVG
}

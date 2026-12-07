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
	"slices"
)

var (
	// internalAttributeNames lists the attributes piko uses only to track elements between
	// the server and the client runtime. They are left out of output no client runtime
	// reads, such as email.
	internalAttributeNames = []string{
		"p-key",
		"partial",
		"p-ref",
	}
)

// IsVoidElement reports whether a tag is an HTML void element, which has no content and
// no closing tag.
//
// Takes tagName (string) which is the tag name to check.
//
// Returns bool which is true for a void element such as input, br or img.
func IsVoidElement(tagName string) bool {
	switch tagName {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

// ElementSelfCloses reports whether an element is written as a self-closing tag: a void
// element, or an SVG shape with no content.
//
// Takes node (*TemplateNode) which is the element.
//
// Returns bool which is true when the element is written as `<tag ... />`.
func ElementSelfCloses(node *TemplateNode) bool {
	return IsVoidElement(node.TagName) ||
		(node.InnerHTML == "" && len(node.Children) == 0 && SelfClosesWhenEmpty(node.TagName))
}

// SelfClosesWhenEmpty reports whether a tag is an SVG shape, which is written as a
// self-closing tag only when it has no content.
//
// Takes tagName (string) which is the tag name to check.
//
// Returns bool which is true for an SVG shape such as path or circle.
func SelfClosesWhenEmpty(tagName string) bool {
	switch tagName {
	case "circle", "ellipse", "feBlend", "feColorMatrix", "feComponentTransfer", "feComposite",
		"feConvolveMatrix", "feDiffuseLighting", "feDisplacementMap", "feDistantLight", "feFlood",
		"feFuncA", "feFuncB", "feFuncG", "feFuncR", "feGaussianBlur", "feImage", "feMergeNode",
		"feMorphology", "feOffset", "fePointLight", "feSpecularLighting", "feSpotLight", "feTile",
		"feTurbulence", "image", "line", "path", "polygon", "polyline", "rect", "stop", "use", "view":
		return true
	}
	return false
}

// IsInternalAttribute reports whether an attribute exists only for the client runtime.
//
// Takes name (string) which is the attribute name.
//
// Returns bool which is true for p-key, partial and p-ref.
func IsInternalAttribute(name string) bool {
	return slices.Contains(internalAttributeNames, name)
}

// FindAttributeWriter returns the first writer for an attribute name.
//
// Takes writers ([]*DirectWriter) which are the element's attribute writers.
// Takes name (string) which is the exact attribute name.
//
// Returns *DirectWriter which is the matching writer, or nil when there is none.
func FindAttributeWriter(writers []*DirectWriter, name string) *DirectWriter {
	for _, writer := range writers {
		if writer != nil && writer.Name == name {
			return writer
		}
	}
	return nil
}

// AppendElementAttributes appends an element's static attributes as ` name="value"`.
//
// The element's own attributes come first, then the attributes it inherits from a
// fragment that it does not carry itself. An attribute with a writer is left out, because
// the writer replaces it, and with filterInternal set the client runtime's internal
// attributes are left out too. Values are written as stored, already escaped.
//
// Takes destination ([]byte) which is the buffer to append to.
// Takes nodeAttributes ([]HTMLAttribute) which are the element's attributes.
// Takes fragmentAttributes ([]HTMLAttribute) which are the inherited attributes.
// Takes writers ([]*DirectWriter) which are the element's attribute writers.
// Takes filterInternal (bool) which leaves out p-key, partial and p-ref.
//
// Returns []byte which is destination with the attributes appended.
func AppendElementAttributes(destination []byte, nodeAttributes, fragmentAttributes []HTMLAttribute, writers []*DirectWriter, filterInternal bool) []byte {
	for index := range nodeAttributes {
		attribute := &nodeAttributes[index]
		if skipsStaticAttribute(attribute.Name, writers, filterInternal) {
			continue
		}
		destination = appendStaticAttribute(destination, attribute)
	}
	for index := range fragmentAttributes {
		attribute := &fragmentAttributes[index]
		if skipsStaticAttribute(attribute.Name, writers, filterInternal) || ContainsAttribute(nodeAttributes, attribute.Name) {
			continue
		}
		destination = appendStaticAttribute(destination, attribute)
	}
	return destination
}

// ContainsAttribute reports whether an attribute with a name is in a slice. A linear
// search suits the few attributes an element has.
//
// Takes attributes ([]HTMLAttribute) which is the slice to search.
// Takes name (string) which is the attribute name.
//
// Returns bool which is true when the slice holds the name.
func ContainsAttribute(attributes []HTMLAttribute, name string) bool {
	for index := range attributes {
		if attributes[index].Name == name {
			return true
		}
	}
	return false
}

// skipsStaticAttribute reports whether a static attribute is left out because a writer
// replaces it or because it is internal and filtered.
//
// Takes name (string) which is the attribute name.
// Takes writers ([]*DirectWriter) which are the element's attribute writers.
// Takes filterInternal (bool) which leaves out internal attributes.
//
// Returns bool which is true when the attribute is not written.
func skipsStaticAttribute(name string, writers []*DirectWriter, filterInternal bool) bool {
	if filterInternal && IsInternalAttribute(name) {
		return true
	}
	return len(writers) > 0 && FindAttributeWriter(writers, name) != nil
}

// appendStaticAttribute appends ` name="value"` for one static attribute.
//
// Takes destination ([]byte) which is the buffer to append to.
// Takes attribute (*HTMLAttribute) which is the attribute to write.
//
// Returns []byte which is destination with the attribute appended.
func appendStaticAttribute(destination []byte, attribute *HTMLAttribute) []byte {
	destination = append(destination, ' ')
	destination = append(destination, attribute.Name...)
	destination = append(destination, '=', '"')
	destination = append(destination, attribute.Value...)
	return append(destination, '"')
}

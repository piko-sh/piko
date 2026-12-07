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

package midend_dto

import (
	"strings"
)

// ComponentKind identifies the kind of component being compiled or emitted.
type ComponentKind uint8

const (
	// ComponentPage is a web page.
	ComponentPage ComponentKind = iota + 1

	// ComponentPartial is a partial, or any other component that is neither a page, an email
	// nor a PDF.
	ComponentPartial

	// ComponentEmail is an email template.
	ComponentEmail

	// ComponentPDF is a PDF template.
	ComponentPDF
)

// ComponentKinds is a set of component kinds, one bit per ComponentKind. A policy or pass
// setting holds the kinds it applies to.
type ComponentKinds uint8

const (
	// NoKinds is the empty set, which turns a setting off.
	NoKinds ComponentKinds = 0

	// AllKinds holds every component kind.
	AllKinds = ComponentKinds(1<<ComponentPage | 1<<ComponentPartial | 1<<ComponentEmail | 1<<ComponentPDF)
)

// Has reports whether the set holds a component kind.
//
// Takes kind (ComponentKind) which is the kind to look for.
//
// Returns bool which is true when the kind is in the set.
func (s ComponentKinds) Has(kind ComponentKind) bool {
	return s&(1<<kind) != 0
}

// Without removes the kinds of another set.
//
// Takes other (ComponentKinds) which holds the kinds to remove.
//
// Returns ComponentKinds which holds the kinds of s that are not in other.
func (s ComponentKinds) Without(other ComponentKinds) ComponentKinds {
	return s &^ other
}

// String lists the kinds in the set in declaration order, or "none" when it is empty.
//
// Returns string which joins the kind names with "+".
func (s ComponentKinds) String() string {
	names := make([]string, 0, int(ComponentPDF))
	for kind := ComponentPage; kind <= ComponentPDF; kind++ {
		if s.Has(kind) {
			names = append(names, kind.String())
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, "+")
}

// String returns the kind's name.
//
// Returns string which is "page", "partial", "email", "pdf" or "unset".
func (k ComponentKind) String() string {
	switch k {
	case ComponentPage:
		return "page"
	case ComponentPartial:
		return "partial"
	case ComponentEmail:
		return "email"
	case ComponentPDF:
		return "pdf"
	default:
		return "unset"
	}
}

// KindsOf builds a set of component kinds.
//
// Takes members (...ComponentKind) which are the kinds in the set.
//
// Returns ComponentKinds which holds one bit per member.
func KindsOf(members ...ComponentKind) ComponentKinds {
	var set ComponentKinds
	for _, member := range members {
		set |= 1 << member
	}
	return set
}

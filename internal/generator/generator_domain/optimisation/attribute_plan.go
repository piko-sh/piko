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

package optimisation

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// AttributeSource identifies the origin of an attribute slot. Static sources precede
// render-time sources regardless of enum order.
type AttributeSource uint8

const (
	// attributeSourcePartialInfo is the partial, partial_name and partial_src metadata of a
	// partial invocation.
	attributeSourcePartialInfo AttributeSource = iota

	// attributeSourcePartialScope is the partial attribute carrying the CSS scope chain of
	// an element that receives no partial info.
	attributeSourcePartialScope

	// AttributeSourceKey is the p-key attribute from the node's effective key.
	AttributeSourceKey

	// attributeSourceRef is the p-ref attribute and its data-pk-partial companion.
	attributeSourceRef

	// attributeSourceAuthor is a static attribute written in the template.
	attributeSourceAuthor

	// AttributeSourceBinding is a p-bind directive or a dynamic attribute other than class
	// and style.
	AttributeSourceBinding

	// AttributeSourceClass is a class attribute built from a dynamic class expression.
	AttributeSourceClass

	// AttributeSourceStyle is a style attribute built from a dynamic style expression or
	// p-show.
	AttributeSourceStyle

	// attributeSourceSrcset is the srcset or sizes attribute of a responsive piko:img.
	attributeSourceSrcset

	// AttributeSourceEvent is a p-on or p-event attribute read by the client.
	AttributeSourceEvent

	// AttributeSourcePartialProps is the partial_props query of a public partial with
	// query-bound props.
	AttributeSourcePartialProps

	// attributeSourceMaterialised is a static attribute the stage has already materialised
	// on the node.
	attributeSourceMaterialised
)

// AttributeSlotKind says where an attribute slot is stored and when its value is known.
type AttributeSlotKind uint8

const (
	// AttributeSlotStatic is an Attributes entry whose name and value are known at build
	// time. It may live in a shared package-level slice.
	AttributeSlotStatic AttributeSlotKind = iota

	// AttributeSlotRuntime is an Attributes entry appended at render time, such as a boolean
	// binding. Its node needs a slice of its own.
	AttributeSlotRuntime

	// AttributeSlotWriter is an AttributeWriters entry whose value is written at render
	// time.
	AttributeSlotWriter
)

// AttributeSlot is one attribute a node emits, as decided by the attribute plan.
type AttributeSlot struct {
	// Key is the dynamic key expression of a writer key slot.
	Key ast_domain.Expression

	// Binding is the dynamic attribute of a binding slot.
	Binding *ast_domain.DynamicAttribute

	// Event is the directive of an event slot.
	Event *ast_domain.Directive

	// Partial is the invoked component of a partial props slot.
	Partial *annotator_dto.VirtualComponent

	// Name is the attribute name.
	Name string

	// Value is the escaped value of a static slot.
	Value string

	// InvocationKey is the partial invocation key of a partial props slot.
	InvocationKey string

	// Source is where the slot comes from.
	Source AttributeSource

	// Kind says where the slot is stored and when its value is known.
	Kind AttributeSlotKind
}

// AttributeEntry holds a single static attribute name and its escaped value.
type AttributeEntry struct {
	// Name is the attribute name.
	Name string

	// Value is the escaped attribute value.
	Value string
}

// AttributePlan records each attribute's position and storage kind and the capacities
// required for the node's attribute slices.
type AttributePlan struct {
	// ScopeID is the node's effective CSS scope chain.
	ScopeID string

	// Slots holds the attributes in canonical order.
	Slots []AttributeSlot

	// StaticCount is the number of static slots.
	StaticCount int

	// RuntimeCount is the number of runtime Attributes slots.
	RuntimeCount int

	// WriterCount is the number of AttributeWriters slots.
	WriterCount int
}

// IsFullyStatic reports whether every slot of the plan is known at build time, as a
// hoisted node requires.
//
// Returns bool which is true when the plan has no runtime or writer slot.
func (plan *AttributePlan) IsFullyStatic() bool {
	return plan.RuntimeCount == 0 && plan.WriterCount == 0
}

// FirstRenderTimeSlot returns the first slot whose value is only known at render time.
//
// Returns AttributeSlot which is the first runtime or writer slot.
// Returns bool which is false when every slot is static.
func (plan *AttributePlan) FirstRenderTimeSlot() (AttributeSlot, bool) {
	for _, slot := range plan.Slots {
		if slot.Kind != AttributeSlotStatic {
			return slot, true
		}
	}
	return newAttributeSlot(AttributeSlotStatic, ""), false
}

// StaticEntries returns the static slots as name and value pairs in canonical order.
//
// Returns []AttributeEntry which holds the static attributes, or nil when there are none.
func (plan *AttributePlan) StaticEntries() []AttributeEntry {
	if plan.StaticCount == 0 {
		return nil
	}
	entries := make([]AttributeEntry, 0, plan.StaticCount)
	for _, slot := range plan.Slots {
		if slot.Kind == AttributeSlotStatic {
			entries = append(entries, AttributeEntry{Name: slot.Name, Value: slot.Value})
		}
	}
	return entries
}

// RenderTimeSlots returns the slots that are emitted as render-time code when the static
// slots live in a shared slice.
//
// Returns []AttributeSlot which holds the runtime and writer slots in canonical order.
func (plan *AttributePlan) RenderTimeSlots() []AttributeSlot {
	slots := make([]AttributeSlot, 0, plan.RuntimeCount+plan.WriterCount)
	for _, slot := range plan.Slots {
		if slot.Kind != AttributeSlotStatic {
			slots = append(slots, slot)
		}
	}
	return slots
}

// count records how many slots of each kind the plan holds.
func (plan *AttributePlan) count() {
	plan.StaticCount, plan.RuntimeCount, plan.WriterCount = 0, 0, 0
	for _, slot := range plan.Slots {
		switch slot.Kind {
		case AttributeSlotStatic:
			plan.StaticCount++
		case AttributeSlotRuntime:
			plan.RuntimeCount++
		case AttributeSlotWriter:
			plan.WriterCount++
		}
	}
}

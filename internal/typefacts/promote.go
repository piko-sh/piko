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

package typefacts

// Side names one operand of a binary expression.
type Side uint8

const (
	// SideLeft is the left operand.
	SideLeft Side = iota

	// SideRight is the right operand.
	SideRight
)

// Promote picks the operand whose type a numeric binary expression promotes to.
//
// The operand with the higher rank wins. On a tie the left operand wins. The caller
// checks that the operands may be combined before asking.
//
// Takes left (TypeRef) which describes the left operand's type.
// Takes right (TypeRef) which describes the right operand's type.
//
// Returns Side which is the operand whose type is the promoted type.
func Promote(left, right TypeRef) Side {
	if rank(left) >= rank(right) {
		return SideLeft
	}
	return SideRight
}

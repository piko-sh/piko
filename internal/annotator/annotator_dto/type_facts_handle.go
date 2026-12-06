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

package annotator_dto

// TypeFacts is a handle on the immutable Go type facts an annotation result was produced
// from.
//
// Results carry the facts that produced them, so readers never ask a builder for its
// current build. The handle is never serialised.
type TypeFacts interface {
	// TypeFactsKey returns the cache key of the type build.
	//
	// Returns string which identifies the build.
	TypeFactsKey() string

	// Weaken returns a reference that does not keep the facts alive.
	//
	// Returns WeakTypeFacts which resolves while another owner still holds the facts.
	Weaken() WeakTypeFacts
}

// WeakTypeFacts refers to type facts without keeping them in memory, for caches that must
// not pin a whole type universe.
type WeakTypeFacts interface {
	// TypeFactsKey returns the cache key of the type build.
	//
	// Returns string which identifies the build.
	TypeFactsKey() string

	// Strengthen returns the facts if they are still in memory.
	//
	// Returns TypeFacts which is the strong handle.
	// Returns bool which is false once the facts were collected.
	Strengthen() (TypeFacts, bool)
}

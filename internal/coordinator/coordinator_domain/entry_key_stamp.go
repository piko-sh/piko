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

package coordinator_domain

import (
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// entryKeyStamp holds the per-entry keys a build planned, so every event delivered to the
// request's sink carries its component's key. It is empty until the build plans its
// entries, and an event delivered before that carries no key.
type entryKeyStamp struct {
	// keys maps hashed names to entry keys once planned.
	keys atomic.Pointer[map[string]string]
}

// newEntryKeyStamp creates a stamp holding the given keys.
//
// Takes keys (map[string]string) which maps hashed names to entry keys, or is nil until
// the build plans its entries.
//
// Returns *entryKeyStamp which stamps events with the keys.
func newEntryKeyStamp(keys map[string]string) *entryKeyStamp {
	stamp := &entryKeyStamp{keys: atomic.Pointer[map[string]string]{}}
	stamp.set(keys)
	return stamp
}

// set records the planned keys. The map is read-only from then on.
//
// Takes keys (map[string]string) which maps hashed names to entry keys.
func (s *entryKeyStamp) set(keys map[string]string) {
	if s == nil || keys == nil {
		return
	}
	s.keys.Store(&keys)
}

// keyOf returns a component's planned entry key.
//
// Takes hashedName (string) which names the component.
//
// Returns string which is empty when no key was planned for it.
func (s *entryKeyStamp) keyOf(hashedName string) string {
	if s == nil {
		return ""
	}
	keys := s.keys.Load()
	if keys == nil {
		return ""
	}
	return (*keys)[hashedName]
}

// stampedSink wraps a sink so each event it receives carries its component's entry key.
//
// Takes sink (annotator_dto.AnnotatedComponentSink) which receives the stamped events.
//
// Returns annotator_dto.AnnotatedComponentSink which delivers a stamped copy of each
// event.
func (s *entryKeyStamp) stampedSink(sink annotator_dto.AnnotatedComponentSink) annotator_dto.AnnotatedComponentSink {
	if s == nil || sink.Deliver == nil {
		return sink
	}
	deliver := sink.Deliver
	return annotator_dto.AnnotatedComponentSink{
		Deliver: func(event *annotator_dto.AnnotatedComponentEvent) {
			stamped := *event
			stamped.EntryKey = s.keyOf(event.HashedName)
			deliver(&stamped)
		},
		FirstSourcePath: sink.FirstSourcePath,
		Generation:      sink.Generation,
	}
}

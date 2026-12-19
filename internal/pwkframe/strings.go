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

package pwkframe

// ReadStrings collects strings from a verified view in index order.
//
// The slice is new, but pinned strings may share the frame's memory. Leave the frame
// unchanged while those strings are in use.
//
// Takes count (int) which is the list's length.
// Takes at (func(int) string) which reads a string by its zero-based index.
//
// Returns []string which holds the strings, or nil when count is zero or negative.
func ReadStrings(count int, at func(int) string) []string {
	if count <= 0 {
		return nil
	}
	values := make([]string, count)
	for index := range values {
		values[index] = at(index)
	}
	return values
}

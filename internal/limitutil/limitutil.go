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

package limitutil

// PositiveOr returns value when it is positive and fallback otherwise.
//
// Takes value (T) which is the configured limit.
// Takes fallback (T) which is the default limit.
//
// Returns T which is the limit to use.
func PositiveOr[T ~int | ~int32 | ~int64](value, fallback T) T {
	if value > 0 {
		return value
	}
	return fallback
}

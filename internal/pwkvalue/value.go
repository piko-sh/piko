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

package pwkvalue

import (
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"
)

var (
	// ErrNotMap reports a dynamic value that is neither a map nor null where a map is
	// expected.
	ErrNotMap = errors.New("dynamic value is not a map")
)

// FromMap converts a map to a dynamic value.
//
// Takes data (map[string]any) which is the map to convert.
// Takes options (...wire.ValueOption) which set the conversion rules and limits.
//
// Returns *wire.Value which holds the map, or nil for a nil map.
// Returns error which wraps wire.ErrValueUnsupported, wire.ErrValueTooDeep or
// wire.ErrValueTooManyNodes and names the key that failed.
func FromMap(data map[string]any, options ...wire.ValueOption) (*wire.Value, error) {
	if data == nil {
		return nil, nil
	}
	value, err := wire.ValueFromAny(data, options...)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// ToMap decodes a map from a verified dynamic value.
//
// Takes view (wire.ValueView) which is the verified value, or the zero view when the
// field is absent.
// Takes options (...wire.ValueOption) which set the conversion limits.
//
// Returns map[string]any which is nil for an absent or null field.
// Returns error which wraps ErrNotMap when the value holds something else, or the
// conversion error when a limit is exceeded.
func ToMap(view wire.ValueView, options ...wire.ValueOption) (map[string]any, error) {
	decoded, err := view.ToAny(options...)
	if err != nil {
		return nil, err
	}
	switch typed := decoded.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return typed, nil
	default:
		return nil, fmt.Errorf("%w: holds %s", ErrNotMap, view.Kind())
	}
}

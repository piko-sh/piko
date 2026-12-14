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

package cli

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"piko.sh/periwinkle/wire"
	"piko.sh/safeconv"
)

const (
	// schemaLimitFrameBytes names the --limit key for reading and verifying a frame.
	schemaLimitFrameBytes = "bytes"

	// schemaLimitJSONBytes names the --limit key for JSON size before indentation.
	schemaLimitJSONBytes = "json-bytes"

	// schemaLimitMaxJSONBytes is the highest JSON output limit accepted, 4 GiB.
	schemaLimitMaxJSONBytes = 4 << 30
)

var (
	// errInspectInvalidLimit reports a --limit value that cannot be used.
	errInspectInvalidLimit = errors.New("invalid limit")

	// schemaVerifyLimitFields maps each --limit key to the wire.VerifyLimits field it sets.
	schemaVerifyLimitFields = map[string]schemaVerifyLimitField{
		"records": {maximum: math.MaxUint64, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxRecordsTotal = value
		}},
		"strings": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxStrings = safeconv.Uint64ToUint32(value)
		}},
		"blobs": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxBlobs = safeconv.Uint64ToUint32(value)
		}},
		"depth": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxDepth = safeconv.Uint64ToUint32(value)
		}},
		"dag-nodes": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxDAGNodes = safeconv.Uint64ToUint32(value)
		}},
		"dag-paths": {maximum: math.MaxUint64, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxDAGExpandedPaths = value
		}},
		"record-stride": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxRecordStride = safeconv.Uint64ToUint32(value)
		}},
		"string-bytes": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxStringBytes = safeconv.Uint64ToUint32(value)
		}},
		"blob-bytes": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxBlobBytes = safeconv.Uint64ToUint32(value)
		}},
		"slice-length": {maximum: math.MaxUint32, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxSliceLength = safeconv.Uint64ToUint32(value)
		}},
		"sections": {maximum: math.MaxUint16, apply: func(limits *wire.VerifyLimits, value uint64) {
			limits.MaxSections = safeconv.Uint64ToUint16(value)
		}},
	}
)

// schemaVerifyLimitField describes the wire.VerifyLimits field a --limit key sets.
type schemaVerifyLimitField struct {
	// apply stores the value in its field.
	apply func(limits *wire.VerifyLimits, value uint64)

	// maximum is the largest value the field holds.
	maximum uint64
}

// schemaLimits holds the limits set with --limit for schema inspection.
type schemaLimits struct {
	// verify maps --limit keys to the verification limits passed to the inspector.
	verify map[string]uint64

	// frameBytes caps the frame size, or is zero for the default.
	frameBytes uint64

	// jsonBytes caps the JSON size before indentation, or is zero for the default.
	jsonBytes uint64
}

// set records one --limit key=value pair.
//
// Takes assignment (string) which is the flag value, such as slice-length=5000000.
//
// Returns error which wraps errInspectInvalidLimit for a malformed pair, an unknown key
// or a value outside the allowed range of positive integers.
func (l *schemaLimits) set(assignment string) error {
	key, text, found := strings.Cut(assignment, "=")
	if !found {
		return fmt.Errorf("%w: %q is not key=value", errInspectInvalidLimit, assignment)
	}
	value, err := strconv.ParseUint(strings.TrimSpace(text), 10, 64)
	if err != nil || value == 0 {
		return fmt.Errorf("%w: %s needs a positive whole number", errInspectInvalidLimit, key)
	}
	switch key {
	case schemaLimitFrameBytes:
		return setBoundedLimit(&l.frameBytes, key, value, wire.MaxWireBytesV1)
	case schemaLimitJSONBytes:
		return setBoundedLimit(&l.jsonBytes, key, value, schemaLimitMaxJSONBytes)
	}
	field, known := schemaVerifyLimitFields[key]
	if !known {
		return fmt.Errorf("%w: unknown key %q (keys: %s)", errInspectInvalidLimit, key, strings.Join(schemaLimitKeys(), ", "))
	}
	if value > field.maximum {
		return fmt.Errorf("%w: %s is larger than %d", errInspectInvalidLimit, key, field.maximum)
	}
	if l.verify == nil {
		l.verify = make(map[string]uint64)
	}
	l.verify[key] = value
	return nil
}

// isSet reports whether any limit was given.
//
// Returns bool which is true when at least one --limit was given.
func (l *schemaLimits) isSet() bool {
	return l.frameBytes != 0 || l.jsonBytes != 0 || len(l.verify) > 0
}

// frameLimit returns the largest frame accepted.
//
// Returns uint64 which is the --limit bytes value or the default.
func (l *schemaLimits) frameLimit() uint64 {
	return cmp.Or(l.frameBytes, schemaInspectMaxFrameBytes)
}

// jsonLimit limits the size of the JSON before indentation.
//
// Returns int which is the requested or default limit, capped at math.MaxInt.
func (l *schemaLimits) jsonLimit() int {
	return safeconv.Uint64ToInt(cmp.Or(l.jsonBytes, schemaInspectMaxJSONBytes))
}

// verifyLimits builds the verification limits for the inspector.
//
// The standard defaults apply to every limit not given, with MaxBytes set to the frame
// limit.
//
// Returns *wire.VerifyLimits which holds the limits.
func (l *schemaLimits) verifyLimits() *wire.VerifyLimits {
	limits := wire.DefaultVerifyLimits(wire.WithMaxBytes(l.frameLimit()))
	for key, value := range l.verify {
		schemaVerifyLimitFields[key].apply(&limits, value)
	}
	return &limits
}

// setBoundedLimit stores a byte limit after checking its upper bound.
//
// Takes target (*uint64) which receives the limit.
// Takes key (string) which names the limit in errors.
// Takes value (uint64) which is the requested limit.
// Takes maximum (uint64) which is the largest accepted limit.
//
// Returns error which wraps errInspectInvalidLimit when value exceeds maximum.
func setBoundedLimit(target *uint64, key string, value, maximum uint64) error {
	if value > maximum {
		return fmt.Errorf("%w: %s is larger than %d", errInspectInvalidLimit, key, maximum)
	}
	*target = value
	return nil
}

// schemaLimitKeys lists every --limit key in order.
//
// Returns []string which holds the keys.
func schemaLimitKeys() []string {
	keys := slices.Collect(maps.Keys(schemaVerifyLimitFields))
	keys = append(keys, schemaLimitFrameBytes, schemaLimitJSONBytes)
	slices.Sort(keys)
	return keys
}

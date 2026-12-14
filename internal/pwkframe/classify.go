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

import (
	"errors"

	"piko.sh/periwinkle/wire"
)

// IsTruncated checks whether the available bytes fall short of a complete frame.
//
// A valid header can declare more bytes than are present even when Open reports a length
// error instead of wire.ErrTruncated.
//
// Takes buffer ([]byte) which is the frame that failed to open.
// Takes err (error) which is the error from the generated Open function.
//
// Returns bool which is true for wire.ErrTruncated, an incomplete header or a declared
// size larger than the buffer.
func IsTruncated(buffer []byte, err error) bool {
	if errors.Is(err, wire.ErrTruncated) || len(buffer) < wire.ShortHeaderSize {
		return true
	}
	header, parseErr := wire.ParseHeader(buffer)
	if parseErr != nil {
		return errors.Is(parseErr, wire.ErrTruncated)
	}
	return uint64(header.TotalByteLength) > uint64(len(buffer))
}

// IsSchemaMismatch identifies incompatible schemas, unsupported versions and invalid
// magic bytes.
//
// Takes err (error) which is the error from the generated Open function.
//
// Returns bool which is true for wire.ErrSchemaMismatch, wire.ErrUnsupportedVersion and
// wire.ErrInvalidMagic.
func IsSchemaMismatch(err error) bool {
	return errors.Is(err, wire.ErrSchemaMismatch) ||
		errors.Is(err, wire.ErrUnsupportedVersion) ||
		errors.Is(err, wire.ErrInvalidMagic)
}

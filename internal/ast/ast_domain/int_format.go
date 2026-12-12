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

package ast_domain

import (
	"piko.sh/safeconv"
)

const (
	// digits100 stores the two-digit decimal representations of 00 through 99 in read-only
	// memory with zero GC pointers.
	digits100 = "00010203040506070809" +
		"10111213141516171819" +
		"20212223242526272829" +
		"30313233343536373839" +
		"40414243444546474849" +
		"50515253545556575859" +
		"60616263646566676869" +
		"70717273747576777879" +
		"80818283848586878889" +
		"90919293949596979899"

	// singleDigitLimit is the exclusive upper bound for single-digit integers.
	singleDigitLimit = 10

	// smallIntLimit is the exclusive upper bound for two-digit integers and the radix for
	// digits100 pair extraction.
	smallIntLimit = 100

	// fourDigitLimit is the exclusive upper bound for the direct three- and four-digit fast
	// path.
	fourDigitLimit = 10000

	// maxUint64Digits is the maximum decimal digit count of a uint64 value.
	maxUint64Digits = 20

	// asciiZero is the ASCII byte value for the digit '0'.
	asciiZero = '0'
)

// AppendIntFast appends the base-10 string form of value to destination. Single-digit
// values [0, 9] append inline within Go's inlining budget; all other values format out of
// line using the pointer-free digits100 table without calling strconv.
//
// Takes destination ([]byte) which receives the formatted bytes.
// Takes value (int64) which is the integer to format.
//
// Returns []byte which is destination with the formatted integer appended.
func AppendIntFast(destination []byte, value int64) []byte {
	if value >= 0 && value < singleDigitLimit {
		return append(destination, byte(asciiZero+value))
	}
	return appendIntSlow(destination, value)
}

// AppendUintFast appends the base-10 string form of value to destination. Single-digit
// values [0, 9] append inline within Go's inlining budget; larger values format out of
// line using the pointer-free digits100 table without calling strconv.
//
// Takes destination ([]byte) which receives the formatted bytes.
// Takes value (uint64) which is the unsigned integer to format.
//
// Returns []byte which is destination with the formatted integer appended.
func AppendUintFast(destination []byte, value uint64) []byte {
	if value < singleDigitLimit {
		return append(destination, byte(asciiZero+value))
	}
	return appendUintSlow(destination, value)
}

// appendIntSlow appends a signed decimal integer, including math.MinInt64. Adjusting
// negative values before negation keeps the magnitude calculation in range.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes value (int64) which lies outside [0, 9].
//
// Returns []byte which contains the prefix followed by the decimal representation.
//
//go:noinline
func appendIntSlow(destination []byte, value int64) []byte {
	out := destination
	var magnitude uint64
	if value < 0 {
		out = append(out, '-')
		magnitude = safeconv.Int64ToUint64Reinterpret(-(value + 1)) + 1
		if magnitude < singleDigitLimit {
			return append(out, byte(asciiZero+magnitude))
		}
	} else {
		magnitude = safeconv.Int64ToUint64Reinterpret(value)
	}
	if magnitude < smallIntLimit {
		pairIndex := magnitude * 2
		return append(out, digits100[pairIndex], digits100[pairIndex+1])
	}
	if magnitude < fourDigitLimit {
		return appendUintThreeOrFourDigits(out, magnitude)
	}
	return appendUintLarge(out, magnitude)
}

// appendUintSlow appends an integer in decimal form.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes value (uint64) which is at least 10.
//
// Returns []byte which contains the prefix followed by the decimal representation.
//
//go:noinline
func appendUintSlow(destination []byte, value uint64) []byte {
	if value < smallIntLimit {
		pairIndex := value * 2
		return append(destination, digits100[pairIndex], digits100[pairIndex+1])
	}
	if value < fourDigitLimit {
		return appendUintThreeOrFourDigits(destination, value)
	}
	return appendUintLarge(destination, value)
}

// appendUintThreeOrFourDigits appends an integer in decimal form.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes value (uint64) which lies in [100, 9999].
//
// Returns []byte which contains the prefix followed by the decimal representation.
func appendUintThreeOrFourDigits(destination []byte, value uint64) []byte {
	high := value / smallIntLimit
	low := (value - high*smallIntLimit) * 2
	if high < singleDigitLimit {
		return append(destination, byte(asciiZero+high), digits100[low], digits100[low+1])
	}
	highPair := high * 2
	return append(destination, digits100[highPair], digits100[highPair+1], digits100[low], digits100[low+1])
}

// appendUintLarge appends an integer in decimal form.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes value (uint64) which is at least 10000.
//
// Returns []byte which contains the prefix followed by the decimal representation.
func appendUintLarge(destination []byte, value uint64) []byte {
	var digits [maxUint64Digits]byte
	position := len(digits)
	remaining := value
	for remaining >= smallIntLimit {
		next := remaining / smallIntLimit
		pairIndex := (remaining - next*smallIntLimit) * 2
		position -= 2
		digits[position+1] = digits100[pairIndex+1]
		digits[position] = digits100[pairIndex]
		remaining = next
	}
	if remaining < singleDigitLimit {
		position--
		digits[position] = byte(asciiZero + remaining)
	} else {
		pairIndex := remaining * 2
		position -= 2
		digits[position+1] = digits100[pairIndex+1]
		digits[position] = digits100[pairIndex]
	}
	return append(destination, digits[position:]...)
}

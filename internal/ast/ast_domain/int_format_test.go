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
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAppendIntFast_MatchesStrconv(t *testing.T) {
	t.Parallel()

	for value := int64(-1000); value <= 10000; value++ {
		want := strconv.AppendInt(nil, value, 10)
		got := AppendIntFast(nil, value)
		assert.Equal(t, string(want), string(got), "value=%d", value)
	}

	extremes := []int64{
		math.MinInt64,
		math.MinInt64 + 1,
		-1000000000000,
		-1000000,
		-100000,
		-10000,
		-9999,
		-1000,
		-999,
		-100,
		-99,
		-10,
		-9,
		-1,
		0,
		1,
		9,
		10,
		99,
		100,
		999,
		1000,
		9999,
		10000,
		99999,
		100000,
		999999,
		1000000,
		math.MaxInt32,
		math.MinInt32,
		math.MaxInt64 - 1,
		math.MaxInt64,
	}
	for _, value := range extremes {
		want := strconv.AppendInt([]byte("id="), value, 10)
		got := AppendIntFast([]byte("id="), value)
		assert.Equal(t, string(want), string(got), "extreme=%d", value)
	}
}

func TestAppendUintFast_MatchesStrconv(t *testing.T) {
	t.Parallel()

	for value := uint64(0); value <= 10000; value++ {
		want := strconv.AppendUint(nil, value, 10)
		got := AppendUintFast(nil, value)
		assert.Equal(t, string(want), string(got), "value=%d", value)
	}

	extremes := []uint64{
		99999,
		100000,
		999999,
		1000000,
		math.MaxUint32,
		math.MaxInt64,
		uint64(math.MaxInt64) + 1,
		math.MaxUint64 - 1,
		math.MaxUint64,
	}
	for _, value := range extremes {
		want := strconv.AppendUint([]byte("u="), value, 10)
		got := AppendUintFast([]byte("u="), value)
		assert.Equal(t, string(want), string(got), "extreme=%d", value)
	}
}

func TestAppendIntFast_ZeroAllocations(t *testing.T) {
	buffer := make([]byte, 0, 32)

	intValues := []int64{0, 7, 42, 180, 1023, 10000, -5, -42, -180, -1023, -987654321, math.MinInt64, math.MaxInt64}
	for _, value := range intValues {
		allocs := testing.AllocsPerRun(100, func() {
			buffer = AppendIntFast(buffer[:0], value)
		})
		assert.Zero(t, allocs, "AppendIntFast(%d) must not allocate", value)
	}

	uintValues := []uint64{0, 7, 99, 180, 1023, 10000, 987654321, math.MaxUint64}
	for _, value := range uintValues {
		allocs := testing.AllocsPerRun(100, func() {
			buffer = AppendUintFast(buffer[:0], value)
		})
		assert.Zero(t, allocs, "AppendUintFast(%d) must not allocate", value)
	}
}

func BenchmarkAppendIntFast(b *testing.B) {
	testCases := []struct {
		name  string
		value int64
	}{
		{name: "1digit", value: 7},
		{name: "2digits", value: 42},
		{name: "3digits", value: 180},
		{name: "4digits", value: 1023},
		{name: "large", value: 9876543210},
		{name: "minInt64", value: math.MinInt64},
	}

	for _, tc := range testCases {
		b.Run(tc.name, func(b *testing.B) {
			buffer := make([]byte, 0, 32)
			b.ReportAllocs()
			for b.Loop() {
				buffer = AppendIntFast(buffer[:0], tc.value)
			}
			_ = buffer
		})
	}
}

func BenchmarkAppendUintFast(b *testing.B) {
	testCases := []struct {
		name  string
		value uint64
	}{
		{name: "1digit", value: 7},
		{name: "2digits", value: 42},
		{name: "3digits", value: 180},
		{name: "4digits", value: 1023},
		{name: "maxUint64", value: math.MaxUint64},
	}

	for _, tc := range testCases {
		b.Run(tc.name, func(b *testing.B) {
			buffer := make([]byte, 0, 32)
			b.ReportAllocs()
			for b.Loop() {
				buffer = AppendUintFast(buffer[:0], tc.value)
			}
			_ = buffer
		})
	}
}

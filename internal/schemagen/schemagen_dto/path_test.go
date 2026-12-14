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

package schemagen_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSharedSchemaPath(t *testing.T) {
	testCases := []struct {
		path string
		want bool
	}{
		{path: "_shared/money.pwk", want: true},
		{path: `billing\_shared\money.pwk`, want: true},
		{path: "_shared/nested/money.pwk", want: true},
		{path: "money.pwk", want: false},
		{path: "_money.pwk", want: false},
		{path: "_shared/_draft.pwk", want: false},
		{path: "_shared/.periwinkle-snapshot.pwk", want: false},
		{path: ".git/_shared/money.pwk", want: false},
		{path: "_shared/testdata/money.pwk", want: false},
		{path: "_shared/money.go", want: false},
		{path: "../_shared/money.pwk", want: false},
		{path: "", want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.path, func(t *testing.T) {
			assert.Equal(t, testCase.want, IsSharedSchemaPath(testCase.path))
		})
	}
}

func TestIsSchemaPath(t *testing.T) {
	testCases := []struct {
		path string
		want bool
	}{
		{path: "order.pwk", want: true},
		{path: "./order.pwk", want: true},
		{path: "billing/v1_init.pwk", want: true},
		{path: `billing\invoice\v1_invoice.pwk`, want: true},
		{path: "testdata.pwk", want: true},
		{path: "", want: false},
		{path: ".", want: false},
		{path: "..", want: false},
		{path: "../order.pwk", want: false},
		{path: "/order.pwk", want: false},
		{path: `\order.pwk`, want: false},
		{path: ".pwk", want: false},
		{path: ".periwinkle-snapshot.pwk", want: false},
		{path: "billing/.periwinkle-snapshot.pwk", want: false},
		{path: "_draft.pwk", want: false},
		{path: "_old/order.pwk", want: false},
		{path: "billing/_old/order.pwk", want: false},
		{path: ".git/order.pwk", want: false},
		{path: "testdata/order.pwk", want: false},
		{path: "billing/testdata/order.pwk", want: false},
		{path: "ORDER.PWK", want: false},
		{path: "order.pwk~", want: false},
		{path: "order.go", want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.path, func(t *testing.T) {
			assert.Equal(t, testCase.want, IsSchemaPath(testCase.path))
		})
	}
}

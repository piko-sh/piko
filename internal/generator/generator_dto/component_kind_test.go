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

package generator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/midend/midend_dto"
)

func TestComponentKindOf_NamesEmailAndPDFBeforePage(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		request GenerateRequest
		want    midend_dto.ComponentKind
	}{
		{name: "a page", request: GenerateRequest{IsPage: true}, want: midend_dto.ComponentPage},
		{name: "a partial", request: GenerateRequest{}, want: midend_dto.ComponentPartial},
		{name: "an email", request: GenerateRequest{IsEmail: true, IsPage: true}, want: midend_dto.ComponentEmail},
		{name: "a PDF", request: GenerateRequest{IsPdf: true, IsPage: true}, want: midend_dto.ComponentPDF},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, ComponentKindOf(testCase.request))
		})
	}
}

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

package inspector_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestPrepareLite(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		stdlibData *inspector_dto.TypeData
		wantErr    error
	}{
		{name: "a builder without standard library data reports why it cannot build", stdlibData: nil, wantErr: errLiteStandardLibraryMissing},
		{name: "a builder with standard library data builds the overlay", stdlibData: minimalStdlib(), wantErr: nil},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			builder := NewTypeBuilder(inspector_dto.Config{}, WithLiteMode(testCase.stdlibData))
			prepared, err := builder.PrepareLite(t.Context(), &inspector_dto.TypeBuildRequest{
				Overlay: map[string][]byte{"/app/main.go": []byte("package main\n")},
			})

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, prepared)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, prepared)
		})
	}
}

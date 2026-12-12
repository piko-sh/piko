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

package render_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

type stubBodySession struct {
	releases int
}

func (s *stubBodySession) ReleaseBody() {
	s.releases++
}

func TestRenderedBody_Release(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver is safe", func(t *testing.T) {
		t.Parallel()

		var body *RenderedBody
		assert.NotPanics(t, func() { body.Release() })
	})

	t.Run("nil session is safe", func(t *testing.T) {
		t.Parallel()

		body := &RenderedBody{}
		assert.NotPanics(t, func() { body.Release() })
	})

	t.Run("releases session once and is idempotent", func(t *testing.T) {
		t.Parallel()

		session := &stubBodySession{}
		body := &RenderedBody{
			Session:     session,
			Diagnostics: []*pagecontract_dto.RuntimeDiagnostic{{Code: "W123"}},
		}

		body.Release()
		body.Release()

		assert.Equal(t, 1, session.releases)
		assert.Nil(t, body.Session)
		assert.Nil(t, body.Diagnostics)
	})
}

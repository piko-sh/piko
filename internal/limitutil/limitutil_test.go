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

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestPositiveOr(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 42, PositiveOr(42, 100))
	assert.Equal(t, 1, PositiveOr(1, 999))
	assert.Equal(t, 100, PositiveOr(0, 100))
	assert.Equal(t, 100, PositiveOr(-5, 100))
	assert.Equal(t, int64(50000), PositiveOr(int64(50000), int64(100000)))
	assert.Equal(t, int64(100000), PositiveOr(int64(-1), int64(100000)))
	assert.Equal(t, time.Second, PositiveOr(time.Duration(0), time.Second))
	assert.Equal(t, time.Minute, PositiveOr(time.Minute, time.Second))
}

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

package piko

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIdentity_DescribesTheRunningProcess(t *testing.T) {
	t.Parallel()

	identity := Identity()
	hostname, err := os.Hostname()

	assert.NotEmpty(t, identity.InstanceID)
	assert.False(t, identity.StartedAt.IsZero())
	if err == nil {
		assert.Equal(t, hostname, identity.Hostname)
	}
	assert.Equal(t, identity, Identity(), "the identity is resolved once per process")
}

func TestIdentityIsStable(t *testing.T) {
	t.Parallel()

	first := Identity()

	assert.NotEmpty(t, first.InstanceID)
	assert.NotEmpty(t, first.ServiceName)
	assert.Equal(t, first, Identity(), "the identity is resolved once")
}

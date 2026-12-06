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

package bootstrap

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenProjectSandboxPropagatesFactoryError(t *testing.T) {
	t.Parallel()

	factoryErr := errors.New("sandbox factory unavailable")
	c := NewContainer()
	c.sandboxFactoryOnce.Do(func() { c.sandboxFactoryErr = factoryErr })

	sandbox, err := c.openProjectSandbox(t.TempDir())

	require.ErrorIs(t, err, factoryErr)
	require.Nil(t, sandbox)
}

func TestOpenProjectSandboxReadsProjectRoot(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	c := NewContainer()
	c.serverConfig.Paths.BaseDir = new(baseDir)
	c.serverConfig.Security.Sandbox.Enabled = new(true)

	sandbox, err := c.openProjectSandbox(baseDir)

	require.NoError(t, err)
	require.NotNil(t, sandbox)
	require.NoError(t, sandbox.Close())
}

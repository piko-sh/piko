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

package schemagen_domain

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

type disappearingFactory struct {
	safedisk.Factory
	failReadWrite bool
}

func (f *disappearingFactory) Create(purpose, directory string, mode safedisk.Mode) (safedisk.Sandbox, error) {
	if f.failReadWrite && mode == safedisk.ModeReadWrite {
		return nil, fs.ErrNotExist
	}
	return f.Factory.Create(purpose, directory, mode)
}

type statErrorFactory struct {
	safedisk.Factory
	statErr error
}

func (f *statErrorFactory) Create(_ string, directory string, mode safedisk.Mode) (safedisk.Sandbox, error) {
	mock := safedisk.NewMockSandbox(directory, mode)
	mock.StatErr = f.statErr
	return mock, nil
}

func TestOpenSandbox_ReturnsNonNotExistStatError(t *testing.T) {
	project := newTestProject(t)
	statErr := errors.New("permission denied")
	service := NewService(&statErrorFactory{Factory: project.factory, statErr: statErr}, &Config{
		BaseDirectory:    project.root,
		SchemasDirectory: "schemas",
		ModuleName:       testModuleName,
	})

	_, err := service.Discover(t.Context())
	require.ErrorIs(t, err, statErr)
}

func TestDisappearingSchemasDirectoryDoesNotPanic(t *testing.T) {
	project := newTestProject(t)
	orderPath := project.write(t, "order.pwk", orderSchema(""))
	service := NewService(&disappearingFactory{Factory: project.factory, failReadWrite: true}, &Config{
		BaseDirectory:    project.root,
		SchemasDirectory: "schemas",
		ModuleName:       testModuleName,
	})

	allReport, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	assert.Empty(t, allReport.Packages)

	pkgReport, err := service.RegeneratePackage(t.Context(), orderPath, schemagen_dto.CompatibilityWarn)
	require.NoError(t, err)
	assert.Empty(t, pkgReport.Packages)
}

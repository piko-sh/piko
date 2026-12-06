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

package quickpackages

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

func TestLoadOptionsDefaultToALocalGOMAXPROCSLimit(t *testing.T) {
	t.Parallel()

	var custom atomic.Int64
	acquirer := SlotAcquirer(func(context.Context) (func(), error) {
		custom.Add(1)
		return func() {}, nil
	})
	release, err := LoadOptions{AcquireTypeCheckSlot: acquirer}.typeCheckSlots()(t.Context())
	require.NoError(t, err)
	release()
	assert.Equal(t, int64(1), custom.Load())

	release, err = LoadOptions{AcquireTypeCheckSlot: nil}.typeCheckSlots()(t.Context())
	require.NoError(t, err)
	release()
	release()
}

func TestLoadOptionsLimitsDefaultHighAndAcceptOverrides(t *testing.T) {
	t.Parallel()

	defaults := LoadOptions{}.resolvedLimits()
	assert.Equal(t, defaultGoListTimeout, defaults.goListTimeout)
	assert.Equal(t, defaultMaxGoListOutputBytes, defaults.maxGoListOutputBytes)
	assert.Equal(t, defaultLoadWorkers, defaults.workers)

	overridden := LoadOptions{}.WithLimits(WithGoListTimeout(time.Minute), WithMaxGoListOutputBytes(1024), WithLoadWorkers(2)).resolvedLimits()
	assert.Equal(t, time.Minute, overridden.goListTimeout)
	assert.Equal(t, 1024, overridden.maxGoListOutputBytes)
	assert.Equal(t, 2, overridden.workers)

	ignored := LoadOptions{}.WithLimits(WithGoListTimeout(-time.Second), WithMaxGoListOutputBytes(0), WithLoadWorkers(-1)).resolvedLimits()
	assert.Equal(t, defaults, ignored)
}

func TestLocalSlotAcquirerHonoursCancellation(t *testing.T) {
	t.Parallel()

	acquire := newLocalSlotAcquirer(1)
	release, err := acquire(t.Context())
	require.NoError(t, err)
	cause := errors.New("load abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	_, err = acquire(ctx)
	require.ErrorIs(t, err, cause)
	release()
	release, err = acquire(t.Context())
	require.NoError(t, err)
	release()
}

func TestTypeCheckUsesTheSuppliedAcquirer(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "foo.go", "package foo\nvar X = 1\n", parser.ParseComments)
	require.NoError(t, err)

	var acquired, released atomic.Int64
	st := &typeCheckState{
		fileSet: fileSet,
		sizes:   types.SizesFor("gc", runtime.GOARCH),
		acquireSlot: func(context.Context) (func(), error) {
			acquired.Add(1)
			return func() { released.Add(1) }, nil
		},
	}
	loader := &loaderPkg{
		Package: &packages.Package{PkgPath: "test/foo", Name: "foo", Syntax: []*ast.File{file}, Imports: map[string]*packages.Package{}},
		initial: true,
	}
	loader.Types = types.NewPackage("test/foo", "foo")
	st.typeCheckPackage(t.Context(), loader)

	assert.Equal(t, int64(1), acquired.Load())
	assert.Equal(t, int64(1), released.Load())
	assert.True(t, loader.Types.Complete())
}

func TestTypeCheckRecordsAnErrorWhenNoSlotCanBeTaken(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "foo.go", "package foo\n", parser.ParseComments)
	require.NoError(t, err)
	st := &typeCheckState{
		fileSet: fileSet,
		sizes:   types.SizesFor("gc", runtime.GOARCH),
		acquireSlot: func(context.Context) (func(), error) {
			return nil, errors.New("analysis superseded")
		},
	}
	loader := &loaderPkg{
		Package: &packages.Package{PkgPath: "test/foo", Name: "foo", Syntax: []*ast.File{file}, Imports: map[string]*packages.Package{}},
		initial: true,
	}
	loader.Types = types.NewPackage("test/foo", "foo")
	st.typeCheckPackage(t.Context(), loader)

	require.Len(t, loader.Errors, 1)
	assert.Contains(t, loader.Errors[0].Msg, "analysis superseded")
	assert.Nil(t, loader.TypesInfo)
}

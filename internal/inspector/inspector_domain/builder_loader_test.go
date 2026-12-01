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
	"context"
	"go/token"
	"testing"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

func TestAggregatePackageErrors_NoErrors(t *testing.T) {
	t.Parallel()
	root := &packages.Package{PkgPath: "example.com/app", Imports: map[string]*packages.Package{}}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.NoError(t, err)
}

func TestAggregatePackageErrors_RootTypeErrorIsFatal(t *testing.T) {
	t.Parallel()
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "undefined: Foo", Kind: packages.TypeError},
		},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "undefined: Foo")
}

func TestAggregatePackageErrors_RootTypeErrorToleratedWhenBestEffort(t *testing.T) {
	t.Parallel()
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "undefined: Foo", Kind: packages.TypeError},
			{Msg: "expected declaration", Kind: packages.ParseError},
		},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, true)
	require.NoError(t, err, "best-effort introspection must not abort on root type or parse errors")
}

func TestAggregatePackageErrors_RootListErrorFatalEvenWhenTolerant(t *testing.T) {
	t.Parallel()
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "no required module provides package github.com/missing/module", Kind: packages.ListError},
		},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, true)
	require.Error(t, err, "a package-list error leaves nothing to introspect and stays fatal")
	assert.Contains(t, err.Error(), "no required module provides package")
}

func TestAggregatePackageErrors_DependencyTypeErrorIsSkipped(t *testing.T) {
	t.Parallel()
	dep := &packages.Package{
		PkgPath: "github.com/mattn/go-sqlite3",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "undefined: SQLiteConn", Kind: packages.TypeError},
			{Msg: "undefined: SQLiteStmt", Kind: packages.TypeError},
		},
	}
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{"github.com/mattn/go-sqlite3": dep},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.NoError(t, err)
}

func TestAggregatePackageErrors_DependencyListErrorIsFatal(t *testing.T) {
	t.Parallel()
	dep := &packages.Package{
		PkgPath: "github.com/missing/module",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "no required module provides package github.com/missing/module", Kind: packages.ListError},
		},
	}
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{"github.com/missing/module": dep},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no required module provides package")
}

func TestAggregatePackageErrors_DependencyParseErrorIsSkipped(t *testing.T) {
	t.Parallel()
	dep := &packages.Package{
		PkgPath: "github.com/example/dep",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "parsing some_cgo_file.go: expected declaration", Kind: packages.ParseError},
		},
	}
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{"github.com/example/dep": dep},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.NoError(t, err)
}

func TestAggregatePackageErrors_IgnorableErrorSkippedRegardless(t *testing.T) {
	t.Parallel()

	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "undefined: _Ctype_int", Kind: packages.TypeError},
		},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.NoError(t, err)
}

func TestAggregatePackageErrors_TransitiveDependencyTypeErrorIsSkipped(t *testing.T) {
	t.Parallel()
	transitiveDep := &packages.Package{
		PkgPath: "github.com/example/transitive",
		Imports: map[string]*packages.Package{},
		Errors: []packages.Error{
			{Msg: "undefined: SomeCgoType", Kind: packages.TypeError},
		},
	}
	dep := &packages.Package{
		PkgPath: "github.com/example/dep",
		Imports: map[string]*packages.Package{"github.com/example/transitive": transitiveDep},
	}
	root := &packages.Package{
		PkgPath: "example.com/app",
		Imports: map[string]*packages.Package{"github.com/example/dep": dep},
	}
	err := aggregatePackageErrors(context.Background(), []*packages.Package{root}, false)
	require.NoError(t, err)
}

func TestIsIgnorablePackageError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		message  string
		expected bool
	}{
		{"imported and not used", `"fmt" imported and not used`, true},
		{"imported as X and not used", `"fmt" imported as f and not used`, true},
		{"no Go files", "no Go files in /some/dir", true},
		{"build constraints", "build constraints exclude all Go files in /some/dir", true},
		{"CGo _C type", "undefined: _C_int", true},
		{"CGo _Ctype", "undefined: _Ctype_int", true},
		{"real undefined", "undefined: Foo", false},
		{"real type error", "cannot use x (type int) as type string", false},
		{"empty message", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.expected, isIgnorablePackageError(tt.message))
		})
	}
}

func TestErrorKindName(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "ListError", errorKindName(packages.ListError))
	assert.Equal(t, "ParseError", errorKindName(packages.ParseError))
	assert.Equal(t, "TypeError", errorKindName(packages.TypeError))
	assert.Equal(t, "UnknownError", errorKindName(packages.ErrorKind(99)))
}

func TestLoaderBuildFlagsDisablesVCSStamping(t *testing.T) {
	assert.Equal(t, []string{"-tags=x", "-buildvcs=false"}, loaderBuildFlags([]string{"-tags=x"}))
	assert.Equal(t, []string{"-buildvcs=true"}, loaderBuildFlags([]string{"-buildvcs=true"}))

	configured := []string{"-tags=x"}
	_ = loaderBuildFlags(configured)
	assert.Equal(t, []string{"-tags=x"}, configured, "the caller's flags must not be modified")
}

func TestParsedSourceRecorderRecordsTheBytesHandedToTheParser(t *testing.T) {
	t.Parallel()

	recorder := newParsedSourceRecorder()
	file, err := recorder.parseFile(token.NewFileSet(), "a.go", []byte("package a\n"))
	require.NoError(t, err)
	hashes := recorder.hashes()
	_, err = recorder.parseFile(token.NewFileSet(), "b.go", []byte("package b\n"))
	require.NoError(t, err)

	assert.Equal(t, "a", file.Name.Name)
	assert.Equal(t, map[string]uint64{"a.go": xxhash.Sum64String("package a\n")}, hashes)
	assert.Len(t, recorder.hashes(), 2)
}

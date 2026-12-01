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

package symboltable

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTable_FindsSymbolsThroughEnclosingScopes(t *testing.T) {
	t.Parallel()

	root := New(nil)
	root.Define(Symbol{Name: "state", CodeGenVarName: "pageData"})
	root.Define(Symbol{Name: "props", CodeGenVarName: "props"})
	loop := New(root)
	loop.Define(Symbol{Name: "item", CodeGenVarName: "item"})
	loop.Define(Symbol{Name: "state", CodeGenVarName: "shadowedState"})

	symbol, found := loop.Find("state")
	require.True(t, found)
	assert.Equal(t, "shadowedState", symbol.CodeGenVarName)

	symbol, found = loop.Find("props")
	require.True(t, found)
	assert.Equal(t, "props", symbol.CodeGenVarName)

	_, found = root.Find("item")
	assert.False(t, found)

	assert.True(t, loop.DefinesInCurrentScope("item"))
	assert.False(t, loop.DefinesInCurrentScope("props"))
	assert.Same(t, root, loop.Parent())
	assert.Nil(t, root.Parent())
}

func TestTable_AllSymbolNamesIsSortedUniqueAndRefreshedOnDefine(t *testing.T) {
	t.Parallel()

	root := New(nil)
	root.Define(Symbol{Name: "state"})
	loop := New(root)
	loop.Define(Symbol{Name: "item"})
	loop.Define(Symbol{Name: "state"})

	assert.Equal(t, []string{"item", "state"}, loop.AllSymbolNames())
	assert.Equal(t, []string{"item", "state"}, loop.AllSymbolNames())

	loop.Define(Symbol{Name: "index"})
	assert.Equal(t, []string{"index", "item", "state"}, loop.AllSymbolNames())
}

func TestTable_CurrentScopeSymbolsYieldsThisScopeInNameOrder(t *testing.T) {
	t.Parallel()

	root := New(nil)
	root.Define(Symbol{Name: "outer"})
	scope := New(root)
	scope.Define(Symbol{Name: "zeta"})
	scope.Define(Symbol{Name: "alpha"})

	var names []string
	for symbol := range scope.CurrentScopeSymbols() {
		names = append(names, symbol.Name)
	}
	assert.Equal(t, []string{"alpha", "zeta"}, names)

	var first []string
	for symbol := range scope.CurrentScopeSymbols() {
		first = append(first, symbol.Name)
		break
	}
	assert.Equal(t, []string{"alpha"}, first)
}

func TestTable_TakingAnotherTablesOwnSymbols(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		take  func(target, source *Table)
		own   []string
		names []string
	}{
		{
			name:  "copying into an empty table takes only the source's own symbols",
			take:  (*Table).DefineCurrentScopeOf,
			names: []string{"alpha", "beta", "delta"},
		},
		{
			name:  "copying keeps the symbols the table already defines",
			take:  (*Table).DefineCurrentScopeOf,
			own:   []string{"gamma"},
			names: []string{"alpha", "beta", "delta", "gamma"},
		},
		{
			name:  "sharing into an empty table takes only the source's own symbols",
			take:  (*Table).ShareCurrentScopeOf,
			names: []string{"alpha", "beta", "delta"},
		},
		{
			name:  "sharing into a table that defines symbols copies instead",
			take:  (*Table).ShareCurrentScopeOf,
			own:   []string{"gamma"},
			names: []string{"alpha", "beta", "delta", "gamma"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			enclosing := New(nil)
			enclosing.Define(Symbol{Name: "outer"})
			source := New(enclosing)
			source.Define(Symbol{Name: "beta"})
			source.Define(Symbol{Name: "alpha"})
			target := New(nil)
			for _, name := range testCase.own {
				target.Define(Symbol{Name: name})
			}
			require.Len(t, target.AllSymbolNames(), len(testCase.own))

			testCase.take(target, source)
			target.Define(Symbol{Name: "delta"})

			assert.Equal(t, testCase.names, sortedNames(target))
			assert.Equal(t, []string{"alpha", "beta"}, sortedNames(source), "the source is never written")
			assert.False(t, target.DefinesInCurrentScope("outer"))
		})
	}
}

func TestTable_TakingFromAnEmptyTableDefinesNothing(t *testing.T) {
	t.Parallel()

	for _, take := range []func(target, source *Table){(*Table).DefineCurrentScopeOf, (*Table).ShareCurrentScopeOf} {
		target := New(nil)
		take(target, New(nil))
		target.Define(Symbol{Name: "alpha"})

		assert.Equal(t, []string{"alpha"}, target.AllSymbolNames())
	}
}

func TestTable_ASharedTableSeesTheSourceUntilItDefinesItsOwn(t *testing.T) {
	t.Parallel()

	source := New(nil)
	source.Define(Symbol{Name: "alpha", CodeGenVarName: "first"})
	shared := New(nil)
	shared.ShareCurrentScopeOf(source)

	found, ok := shared.Find("alpha")
	require.True(t, ok)
	assert.Equal(t, "first", found.CodeGenVarName)

	shared.Define(Symbol{Name: "alpha", CodeGenVarName: "second"})

	found, ok = shared.Find("alpha")
	require.True(t, ok)
	assert.Equal(t, "second", found.CodeGenVarName)
	original, ok := source.Find("alpha")
	require.True(t, ok)
	assert.Equal(t, "first", original.CodeGenVarName)
}

func sortedNames(table *Table) []string {
	var names []string
	for symbol := range table.CurrentScopeSymbols() {
		names = append(names, symbol.Name)
	}
	return names
}

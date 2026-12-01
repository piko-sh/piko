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
	"iter"
	"maps"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// initialSymbolCapacity is the starting size for symbol maps in a table.
	initialSymbolCapacity = 8
)

// Symbol represents a variable or identifier within a specific scope. It stores the
// resolved type, source location, and the final variable name for use in generated Go
// code.
type Symbol struct {
	// TypeInfo holds the resolved type information for this symbol.
	TypeInfo *ast_domain.ResolvedTypeInfo

	// Name is the identifier for the symbol.
	Name string

	// CodeGenVarName is the Go variable name for this symbol in generated code. For
	// partials, it is 'props_<invocationKey>' for props or
	// '<partialHashedName>Data_<invocationKey>' for state.
	CodeGenVarName string

	// SourceInvocationKey is the invocation key of the partial this symbol originates from,
	// used for explicit dependency tracking between partial invocations.
	//
	// Empty for symbols not originating from a partial invocation (e.g., request,
	// built-ins).
	SourceInvocationKey string
}

// Table tracks variable definitions and their visibility within scopes. It forms a linked
// list through the parent pointer to represent nested scopes.
type Table struct {
	// parent points to the outer scope, or nil for the top-level scope.
	parent *Table

	// symbols maps symbol names to their definitions in this scope.
	symbols map[string]Symbol

	// cachedNames stores the result of AllSymbolNames for reuse.
	cachedNames []string

	// namesCached indicates whether cachedNames is valid.
	namesCached bool

	// sharesSymbols is true while symbols belongs to another table. The map is copied before
	// this table defines anything itself.
	sharesSymbols bool
}

// New creates a new table with an optional parent scope.
//
// Takes parent (*Table) which specifies the enclosing scope for symbol lookup, or nil for
// a root scope.
//
// Returns *Table which is the newly created table.
func New(parent *Table) *Table {
	return &Table{
		parent:        parent,
		symbols:       nil,
		cachedNames:   nil,
		namesCached:   false,
		sharesSymbols: false,
	}
}

// Define adds a symbol to the current scope.
//
// The scope's map is made on the first definition, so a scope that defines nothing
// allocates no map, and a map shared from another table is copied first.
//
// Takes symbol (Symbol) which specifies the symbol to add.
func (st *Table) Define(symbol Symbol) {
	switch {
	case st.symbols == nil:
		st.symbols = make(map[string]Symbol, initialSymbolCapacity)
	case st.sharesSymbols:
		st.symbols = maps.Clone(st.symbols)
		st.sharesSymbols = false
	}
	st.symbols[symbol.Name] = symbol
	st.namesCached = false
}

// DefineCurrentScopeOf adds every symbol another table defines in its own scope, without
// the symbols of the scopes enclosing it.
//
// Takes source (*Table) which is the table whose own symbols are copied.
func (st *Table) DefineCurrentScopeOf(source *Table) {
	if len(source.symbols) == 0 {
		return
	}
	if st.symbols == nil {
		st.symbols = maps.Clone(source.symbols)
	} else {
		maps.Copy(st.symbols, source.symbols)
	}
	st.namesCached = false
}

// ShareCurrentScopeOf gives this table the symbols another table defines in its own
// scope, without copying them while this table defines nothing itself.
//
// Its first own definition copies the shared symbols, so this table never writes the
// other one. The other table must not be defined into afterwards. When this table already
// defines symbols, they are copied as DefineCurrentScopeOf does.
//
// Takes source (*Table) which is the table whose own symbols are shared.
func (st *Table) ShareCurrentScopeOf(source *Table) {
	if len(source.symbols) == 0 {
		return
	}
	if st.symbols != nil {
		st.DefineCurrentScopeOf(source)
		return
	}
	st.symbols = source.symbols
	st.sharesSymbols = true
	st.namesCached = false
}

// Find searches for a symbol by name, starting in the current scope and traversing up to
// parent scopes until the symbol is found.
//
// Takes name (string) which specifies the symbol name to search for.
//
// Returns Symbol which is the found symbol if it exists in any accessible scope.
// Returns bool which indicates whether the symbol was found.
func (st *Table) Find(name string) (Symbol, bool) {
	current := st
	for current != nil {
		if symbol, found := current.symbols[name]; found {
			return symbol, true
		}
		current = current.parent
	}
	return Symbol{}, false
}

// AllSymbolNames returns a sorted list of all unique symbol names visible from the
// current scope.
//
// Returns []string which contains the symbol names from this scope and all parent scopes,
// sorted alphabetically.
func (st *Table) AllSymbolNames() []string {
	if st.namesCached {
		return st.cachedNames
	}

	names := make(map[string]struct{})
	current := st
	for current != nil {
		for name := range current.symbols {
			if _, exists := names[name]; !exists {
				names[name] = struct{}{}
			}
		}
		current = current.parent
	}

	st.cachedNames = slices.Sorted(maps.Keys(names))
	st.namesCached = true
	return st.cachedNames
}

// DefinesInCurrentScope reports whether a name is defined in this scope itself, not only
// in an enclosing one.
//
// Takes name (string) which is the symbol name.
//
// Returns bool which is true when this scope defines the name.
func (st *Table) DefinesInCurrentScope(name string) bool {
	_, ok := st.symbols[name]
	return ok
}

// Parent returns the enclosing scope.
//
// Returns *Table which is nil for the top-level scope.
func (st *Table) Parent() *Table {
	return st.parent
}

// CurrentScopeSymbols iterates the symbols this scope defines, in name order.
//
// Returns iter.Seq[Symbol] which yields each symbol of this scope.
func (st *Table) CurrentScopeSymbols() iter.Seq[Symbol] {
	return func(yield func(Symbol) bool) {
		for _, name := range slices.Sorted(maps.Keys(st.symbols)) {
			if !yield(st.symbols[name]) {
				return
			}
		}
	}
}

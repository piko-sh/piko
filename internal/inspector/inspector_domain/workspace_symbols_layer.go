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
	"cmp"
	"slices"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// selfSymbols returns, once per layer, the workspace symbols of the layer's packages in
// sorted order.
//
// Returns []inspector_dto.WorkspaceSymbol which must not be modified.
func (l *TypeLayer) selfSymbols() []inspector_dto.WorkspaceSymbol {
	l.partials.symbolsOnce.Do(func() {
		l.partials.symbols = collectSortedSymbols(l.packages)
		l.partials.counters.countPartialBuild(l.kind)
	})
	return l.partials.symbols
}

// allSymbols lists the view's workspace symbols followed by the module layer's symbols.
//
// Returns []inspector_dto.WorkspaceSymbol which holds every symbol of the merged type
// data.
func (q *querierLayers) allSymbols() []inspector_dto.WorkspaceSymbol {
	view, module := q.view.selfSymbols(), q.module.selfSymbols()
	symbols := make([]inspector_dto.WorkspaceSymbol, 0, len(view)+len(module))
	symbols = append(symbols, view...)
	return append(symbols, module...)
}

// collectSortedSymbols gathers the workspace symbols of a set of packages, sorted by
// package path, container, name, kind and position.
//
// Takes packages (map[string]*inspector_dto.Package) which holds the packages.
//
// Returns []inspector_dto.WorkspaceSymbol which holds the symbols.
func collectSortedSymbols(packages map[string]*inspector_dto.Package) []inspector_dto.WorkspaceSymbol {
	symbols := make([]inspector_dto.WorkspaceSymbol, 0, estimateSymbolCount(&inspector_dto.TypeData{Packages: packages, FileToPackage: nil}))
	for packagePath, pkg := range packages {
		if pkg == nil {
			continue
		}
		symbols = collectPackageSymbols(symbols, pkg, packagePath)
	}
	slices.SortFunc(symbols, compareWorkspaceSymbols)
	return symbols
}

// compareWorkspaceSymbols orders symbols by package path, container, name, kind, file and
// position.
//
// Takes a (inspector_dto.WorkspaceSymbol) which is the first symbol.
// Takes b (inspector_dto.WorkspaceSymbol) which is the second symbol.
//
// Returns int which is negative, zero or positive as a sorts before, with or after b.
func compareWorkspaceSymbols(a, b inspector_dto.WorkspaceSymbol) int {
	return cmp.Or(
		cmp.Compare(a.PackagePath, b.PackagePath),
		cmp.Compare(a.ContainerName, b.ContainerName),
		cmp.Compare(a.Name, b.Name),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.FilePath, b.FilePath),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
	)
}

// GetModuleSymbols returns symbols for the user module and local replacements, or the
// overlay of a lite build. An unlayered full build returns symbols from the entire
// closure.
//
// Returns []inspector_dto.WorkspaceSymbol which holds the symbols in sorted order.
func (ti *TypeQuerier) GetModuleSymbols() []inspector_dto.WorkspaceSymbol {
	if ti.layers == nil {
		return ti.GetAllSymbols()
	}
	return ti.layers.module.selfSymbols()
}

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
	"context"
	"slices"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// selfSymbols collects and caches a layer's sorted workspace symbols.
//
// Returns []inspector_dto.WorkspaceSymbol which is shared and must not be modified.
// Returns error when the scan or wait for a shared result fails.
func (l *TypeLayer) selfSymbols(ctx context.Context) ([]inspector_dto.WorkspaceSymbol, error) {
	return l.partials.symbols.get(ctx, func(ctx context.Context) ([]inspector_dto.WorkspaceSymbol, error) {
		symbols, err := collectSortedSymbols(ctx, l.packages)
		if err != nil {
			return nil, err
		}
		l.partials.counters.countPartialBuild(l.kind)
		return symbols, nil
	})
}

// allSymbols lists the view's workspace symbols followed by the module layer's symbols.
//
// Returns []inspector_dto.WorkspaceSymbol which holds every symbol of the merged type
// data.
// Returns error when the context ends before every package is scanned.
func (q *querierLayers) allSymbols(ctx context.Context) ([]inspector_dto.WorkspaceSymbol, error) {
	view, err := q.view.selfSymbols(ctx)
	if err != nil {
		return nil, err
	}
	module, err := q.module.selfSymbols(ctx)
	if err != nil {
		return nil, err
	}
	symbols := make([]inspector_dto.WorkspaceSymbol, 0, len(view)+len(module))
	symbols = append(symbols, view...)
	return append(symbols, module...), nil
}

// collectSortedSymbols orders workspace symbols by package path, container, name, kind,
// file and position.
//
// Takes packages (PackageSet) which supplies the declarations to scan.
//
// Returns []inspector_dto.WorkspaceSymbol which holds the sorted symbols.
// Returns error which wraps the cancellation cause when scanning is interrupted.
func collectSortedSymbols(ctx context.Context, packages PackageSet) ([]inspector_dto.WorkspaceSymbol, error) {
	symbols := make([]inspector_dto.WorkspaceSymbol, 0, estimateSymbolCount(ctx, packages))
	for packagePath, pkg := range packages.All(ctx) {
		symbols = collectPackageSymbols(symbols, pkg, packagePath)
	}
	if err := materialisationCause(ctx); err != nil {
		return nil, err
	}
	slices.SortFunc(symbols, compareWorkspaceSymbols)
	return symbols, nil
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

// GetModuleSymbols lists symbols in the user module and local replacements.
//
// Lite builds list only overlay symbols. Full builds without layers include all
// dependencies.
//
// Returns []inspector_dto.WorkspaceSymbol which is sorted and must not be modified.
// Returns error when the scan or wait for a shared result fails.
func (ti *TypeQuerier) GetModuleSymbols(ctx context.Context) ([]inspector_dto.WorkspaceSymbol, error) {
	if ti.layers == nil {
		return ti.GetAllSymbols(ctx)
	}
	return ti.layers.module.selfSymbols(ctx)
}

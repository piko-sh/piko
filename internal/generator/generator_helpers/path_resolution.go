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

package generator_helpers

import (
	"bytes"
	"slices"
	"strings"
	"sync"

	"piko.sh/piko/internal/assetpath"
	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	// modulePathCaches is a two-level cache: moduleName -> (path -> resolvedPath). Using two
	// levels with string keys allows sync.Map to use its optimised string path, avoiding
	// allocations on cache hits.
	modulePathCaches sync.Map

	// moduleAliasPrefixBytes is the module alias prefix as bytes, for prefix checks on arena
	// buffers.
	moduleAliasPrefixBytes = []byte(assetpath.ModuleAliasPrefix)
)

// ClearModulePathCaches resets the module path resolution caches.
//
// This is intended for test isolation between iterations.
func ClearModulePathCaches() {
	modulePathCaches = sync.Map{}
}

// ResolveModulePath resolves module-aliased paths (starting with "@/") to their full path
// by prepending the module name.
//
// Does not return errors. If the path starts with @ but moduleName is empty, it returns
// the path unchanged, degrading gracefully rather than causing runtime panics. The error
// surfaces later during registry lookup where it can be properly logged.
//
// Takes path (string) which is the path to resolve, possibly module-aliased.
// Takes moduleName (string) which is the module name to prepend.
//
// Returns string which is the resolved full path, or the original path if no resolution
// is needed.
func ResolveModulePath(path, moduleName string) string {
	suffix, aliased := strings.CutPrefix(path, assetpath.ModuleAliasPrefix)
	if !aliased {
		return path
	}

	if moduleName == "" {
		return path
	}

	if cached, ok := lookupCachedPath(moduleName, path); ok {
		return cached
	}

	resolved := moduleName + "/" + suffix

	cacheI, _ := modulePathCaches.LoadOrStore(moduleName, &sync.Map{})
	cache, ok := cacheI.(*sync.Map)
	if !ok {
		cache = &sync.Map{}
		modulePathCaches.Store(moduleName, cache)
	}
	cache.Store(path, resolved)
	return resolved
}

// lookupCachedPath retrieves a cached resolved path for a module alias.
//
// This helper supports dynamic src attributes (e.g., :src="item.Icon") where the @ alias
// path is only known at runtime and cannot be resolved during generation. Results are
// cached to avoid repeated string allocations for the same paths.
//
// Takes moduleName (string) which identifies the module's cache.
// Takes path (string) which is the potentially aliased path to look up.
//
// Returns string which is the cached resolved path, or empty if not found.
// Returns bool which indicates whether a cached entry was found.
func lookupCachedPath(moduleName, path string) (string, bool) {
	cacheI, ok := modulePathCaches.Load(moduleName)
	if !ok {
		return "", false
	}

	cache, ok := cacheI.(*sync.Map)
	if !ok {
		return "", false
	}

	cached, ok := cache.Load(path)
	if !ok {
		return "", false
	}

	result, ok := cached.(string)
	if !ok {
		return "", false
	}

	return result, true
}

// ResolveModulePathBytes2Arena builds a module-resolved path from two pieces straight
// into an arena buffer. The result matches ResolveModulePath(a+b, moduleName) without the
// heap string join that call needs.
//
// Takes arena (*ast_domain.RenderArena) which provides the output buffer.
// Takes moduleName (string) which replaces a leading "@/" alias.
// Takes a (string) which is the first path piece.
// Takes b (string) which is the second path piece.
//
// Returns *[]byte which holds the resolved path in arena memory.
func ResolveModulePathBytes2Arena(arena *ast_domain.RenderArena, moduleName, a, b string) *[]byte {
	buffer := acquireArenaByteBuf(arena)
	*buffer = append(*buffer, a...)
	*buffer = append(*buffer, b...)
	resolveModuleAliasInPlace(buffer, moduleName)
	return buffer
}

// ResolveModulePathBytes3Arena is the three-piece variant of
// ResolveModulePathBytes2Arena.
//
// Takes arena (*ast_domain.RenderArena) which provides the output buffer.
// Takes moduleName (string) which replaces a leading "@/" alias.
// Takes a (string) which is the first path piece.
// Takes b (string) which is the second path piece.
// Takes c (string) which is the third path piece.
//
// Returns *[]byte which holds the resolved path in arena memory.
func ResolveModulePathBytes3Arena(arena *ast_domain.RenderArena, moduleName, a, b, c string) *[]byte {
	buffer := acquireArenaByteBuf(arena)
	*buffer = append(*buffer, a...)
	*buffer = append(*buffer, b...)
	*buffer = append(*buffer, c...)
	resolveModuleAliasInPlace(buffer, moduleName)
	return buffer
}

// ResolveModulePathBytes4Arena is the four-piece variant of ResolveModulePathBytes2Arena.
//
// Takes arena (*ast_domain.RenderArena) which provides the output buffer.
// Takes moduleName (string) which replaces a leading "@/" alias.
// Takes a (string) which is the first path piece.
// Takes b (string) which is the second path piece.
// Takes c (string) which is the third path piece.
// Takes d (string) which is the fourth path piece.
//
// Returns *[]byte which holds the resolved path in arena memory.
func ResolveModulePathBytes4Arena(arena *ast_domain.RenderArena, moduleName, a, b, c, d string) *[]byte {
	buffer := acquireArenaByteBuf(arena)
	*buffer = append(*buffer, a...)
	*buffer = append(*buffer, b...)
	*buffer = append(*buffer, c...)
	*buffer = append(*buffer, d...)
	resolveModuleAliasInPlace(buffer, moduleName)
	return buffer
}

// acquireArenaByteBuf returns a byte buffer from arena when non-nil, or falls back to the
// shared byte buffer pool when arena is nil.
//
// Takes arena (*ast_domain.RenderArena) which provides the buffer when non-nil.
//
// Returns *[]byte which holds the acquired byte buffer.
func acquireArenaByteBuf(arena *ast_domain.RenderArena) *[]byte {
	if arena == nil {
		return ast_domain.GetByteBuf()
	}
	return arena.GetByteBuf()
}

// resolveModuleAliasInPlace swaps a leading "@/" module alias in buffer for moduleName
// followed by "/", in the same way as ResolveModulePath.
//
// The whole joined path is checked, so an alias split across pieces, or one that follows
// empty pieces, is still resolved. A path without the alias, or an empty moduleName,
// leaves buffer unchanged.
//
// Takes buffer (*[]byte) which holds the joined path and is rewritten in place.
// Takes moduleName (string) which is the module name to put in place of the alias.
func resolveModuleAliasInPlace(buffer *[]byte, moduleName string) {
	path := *buffer
	if moduleName == "" || !bytes.HasPrefix(path, moduleAliasPrefixBytes) {
		return
	}

	prefixLength := len(moduleAliasPrefixBytes)
	suffixLength := len(path) - prefixLength
	headLength := len(moduleName) + 1

	if extra := headLength - prefixLength; extra > 0 {
		path = slices.Grow(path, extra)
	}
	path = path[:headLength+suffixLength]
	copy(path[headLength:], path[prefixLength:prefixLength+suffixLength])
	copy(path, moduleName)
	path[len(moduleName)] = '/'
	*buffer = path
}

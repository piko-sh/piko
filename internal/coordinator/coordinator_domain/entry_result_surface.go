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

package coordinator_domain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"piko.sh/json"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

const (
	// packageSurfaceMemoLimit bounds the number of type builds whose package surfaces are
	// kept.
	packageSurfaceMemoLimit = 4
)

var (
	// errNoEntrySurface reports a build that lacks an input of the entry surface key.
	errNoEntrySurface = errors.New("the build has no entry surface inputs")
)

// packageSurfaceMemo keeps the module package surfaces of recent type builds, so a full
// build served from the same type facts does not digest the packages again.
type packageSurfaceMemo struct {
	// surfaces caches package surfaces by type build key and module path.
	surfaces *boundedmemo.Memo[string, map[string]inspector_domain.PackageSurface]
}

// surfacesOf returns the surface of every package of a type build that belongs to the
// module. Concurrent callers safely share the memo.
//
// Takes prepared (*inspector_domain.PreparedTypes) which is the type build.
// Takes modulePath (string) which is the module's import path.
//
// Returns map[string]inspector_domain.PackageSurface which maps import paths to their
// surfaces. Callers must not modify it.
func (m *packageSurfaceMemo) surfacesOf(ctx context.Context, prepared *inspector_domain.PreparedTypes, modulePath string) map[string]inspector_domain.PackageSurface {
	key := prepared.Key() + fingerprintFieldSeparator + modulePath
	if surfaces, ok := m.surfaces.Get(key); ok {
		return surfaces
	}
	surfaces := modulePackageSurfaces(ctx, prepared, modulePath)
	if ctx.Err() != nil {
		return surfaces
	}
	_ = m.surfaces.Put(key, surfaces)
	return surfaces
}

// newPackageSurfaceMemo creates an empty memo.
//
// Returns *packageSurfaceMemo which is ready for use.
func newPackageSurfaceMemo() *packageSurfaceMemo {
	return &packageSurfaceMemo{
		surfaces: boundedmemo.New(boundedmemo.WithMaxEntries[string, map[string]inspector_domain.PackageSurface](packageSurfaceMemoLimit)),
	}
}

// modulePackageSurfaces digests the packages of a type build that belong to the module.
//
// Takes prepared (*inspector_domain.PreparedTypes) which is the type build.
// Takes modulePath (string) which is the module's import path.
//
// Returns map[string]inspector_domain.PackageSurface which maps import paths to their
// surfaces.
func modulePackageSurfaces(ctx context.Context, prepared *inspector_domain.PreparedTypes, modulePath string) map[string]inspector_domain.PackageSurface {
	surfaces := make(map[string]inspector_domain.PackageSurface)
	packages := prepared.Packages()
	if packages == nil || modulePath == "" {
		return surfaces
	}
	for path, handle := range packages.Handles() {
		if path != modulePath && !strings.HasPrefix(path, modulePath+"/") {
			continue
		}
		pkg, _ := handle.Package(ctx)
		surfaces[path] = inspector_domain.PackageSurfaceOf(pkg)
	}
	return surfaces
}

// entryKeysFor derives reuse keys for the build's components.
//
// When a surface key is unavailable, reuse is limited to the same introspection and type
// facts. Cross-process reuse requires a surface key with a known annotator configuration.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
// Takes typeFacts (annotator_dto.TypeFacts) which are the build's type facts.
// Takes tier1Key (string) which is the build's introspection key.
// Takes contents (map[string][]byte) which holds the build's source contents by path.
//
// Returns map[string]string which maps hashed names to keys, or nil when neither key is
// known.
// Returns bool which is true when the keys are durable.
func (s *coordinatorService) entryKeysFor(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	snapshot *sourceSnapshot,
	virtualModule *annotator_dto.VirtualModule,
	typeFacts annotator_dto.TypeFacts,
	tier1Key string,
	contents map[string][]byte,
) (map[string]string, bool) {
	ctx, l := logger_domain.From(ctx, log)
	surfaceKey, durable, err := s.entrySurfaceKey(ctx, request, snapshot, virtualModule, typeFacts)
	if err != nil {
		l.Trace(ctx, "Entry surface key unavailable; keying entries by the introspection key", logger_domain.Error(err))
		if tier1Key == "" {
			return nil, false
		}
		surfaceKey = "tier1" + fingerprintFieldSeparator + tier1Key + fingerprintFieldSeparator + typeFactsKey(typeFacts)
		durable = false
	}
	return entryResultKeys(virtualModule, surfaceKey, requestFingerprint(request), contents), durable
}

// entrySurfaceKey hashes everything outside a component's import closure that its
// annotation depends on.
//
// That is the build inputs key (type universe and collection content), every component
// script's introspection key and introspection digest, the template surface and layout of
// every Go package of the module other than the components' virtual packages, the action
// manifest and the annotator's configuration key. User Go packages contribute their
// encoded surface rather than their source, so an edit confined to function bodies that
// moves no declaration keeps every entry reusable. Type facts that expose no encoded
// packages contribute their key.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a resolver override.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
// Takes typeFacts (annotator_dto.TypeFacts) which are the build's type facts.
//
// Returns string which is the key.
// Returns bool which is true when the annotator's configuration is known, so the key is
// durable.
// Returns error when an input cannot be read, parsed or digested.
func (s *coordinatorService) entrySurfaceKey(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	snapshot *sourceSnapshot,
	virtualModule *annotator_dto.VirtualModule,
	typeFacts annotator_dto.TypeFacts,
) (string, bool, error) {
	resolver := s.getEffectiveResolver(request)
	if snapshot == nil || resolver == nil || virtualModule == nil || s.entryResults == nil {
		return "", false, errNoEntrySurface
	}
	hasher := newDurableKeyHasher()
	if err := s.writeEntryScriptFields(ctx, hasher, snapshot, resolver); err != nil {
		return "", false, err
	}
	s.writeGoSurfaceFields(ctx, hasher, virtualModule, typeFacts, resolver.GetModuleName())
	if err := writeActionManifestFields(hasher, virtualModule.ActionManifest); err != nil {
		return "", false, err
	}
	configuration, known := s.annotatorConfigurationKey(ctx)
	writeKeyFields(hasher, "annotator", configuration)
	return hasher.hexSum(), known, nil
}

// annotationConfigurationKeyer is the optional part of an annotator that identifies the
// configuration its results depend on.
type annotationConfigurationKeyer interface {
	// AnnotationConfigurationKey identifies the annotator's configuration.
	//
	// Returns string which is the key.
	// Returns bool which is false when the configuration cannot be identified.
	AnnotationConfigurationKey(ctx context.Context) (string, bool)
}

// annotatorConfigurationKey returns the annotator's configuration key.
//
// Returns string which is the key, or a marker when it is unknown.
// Returns bool which is false when the annotator cannot identify its configuration.
func (s *coordinatorService) annotatorConfigurationKey(ctx context.Context) (string, bool) {
	keyer, ok := s.annotator.(annotationConfigurationKeyer)
	if !ok {
		return "unknown", false
	}
	key, known := keyer.AnnotationConfigurationKey(ctx)
	if !known {
		return "unknown", false
	}
	return key, true
}

// writeEntryScriptFields writes the build inputs key and every component script's
// introspection fields.
//
// Takes hasher (io.StringWriter) which receives the fields.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
//
// Returns error when the inputs cannot be listed, read or parsed.
func (s *coordinatorService) writeEntryScriptFields(
	ctx context.Context,
	hasher io.StringWriter,
	snapshot *sourceSnapshot,
	resolver resolver_domain.ResolverPort,
) error {
	inputs, err := s.buildInputsKeyOf(ctx, snapshot, resolver)
	if err != nil {
		return err
	}
	writeKeyFields(hasher, "inputs", inputs)
	sources, err := s.projectSourcesOf(ctx, snapshot, resolver)
	if err != nil {
		return fmt.Errorf("listing components for the entry surface key: %w", err)
	}
	for _, path := range slices.Compact(slices.Sorted(slices.Values(sources.pkFiles))) {
		facts, err := s.scriptFactsOf(ctx, snapshot, resolver, path)
		if err != nil {
			return fmt.Errorf("reading the script of '%s' for the entry surface key: %w", path, err)
		}
		writeKeyFields(hasher, path, introspectionScriptKey(facts), facts.phase1Digest)
	}
	return nil
}

// writeGoSurfaceFields writes the surface and layout of every Go package of the module
// that is not a component's virtual package, or the type facts key when the facts expose
// no encoded packages.
//
// Takes hasher (io.StringWriter) which receives the fields.
// Takes virtualModule (*annotator_dto.VirtualModule) which names the virtual packages.
// Takes typeFacts (annotator_dto.TypeFacts) which are the build's type facts.
// Takes modulePath (string) which is the module's import path.
func (s *coordinatorService) writeGoSurfaceFields(
	ctx context.Context,
	hasher io.StringWriter,
	virtualModule *annotator_dto.VirtualModule,
	typeFacts annotator_dto.TypeFacts,
	modulePath string,
) {
	prepared, ok := typeFacts.(annotator_domain.PreparedTypeFacts)
	if !ok || prepared.Prepared() == nil {
		writeKeyFields(hasher, "types", typeFactsKey(typeFacts))
		return
	}
	surfaces := s.entryResults.surfaces.surfacesOf(ctx, prepared.Prepared(), modulePath)
	writeKeyFields(hasher, "go-surfaces")
	for _, path := range slices.Sorted(maps.Keys(surfaces)) {
		if _, virtual := virtualModule.ComponentsByGoPath[path]; virtual {
			continue
		}
		surface := surfaces[path]
		writeKeyFields(hasher, path, surface.Surface, surface.Layout)
	}
}

// writeActionManifestFields writes the discovered actions, which annotation reads
// alongside the type facts.
//
// Takes hasher (io.StringWriter) which receives the fields.
// Takes manifest (*annotator_dto.ActionManifest) which may be nil.
//
// Returns error when the actions cannot be encoded.
func writeActionManifestFields(hasher io.StringWriter, manifest *annotator_dto.ActionManifest) error {
	if manifest == nil {
		writeKeyFields(hasher, "actions")
		return nil
	}
	encoded, err := json.ConfigStd.Marshal(manifest.Actions)
	if err != nil {
		return fmt.Errorf("encoding the action manifest for the entry surface key: %w", err)
	}
	writeKeyFields(hasher, "actions", hashBytes(encoded))
	return nil
}

// typeFactsKey returns the key of type facts.
//
// Takes typeFacts (annotator_dto.TypeFacts) which may be nil.
//
// Returns string which is empty for nil facts.
func typeFactsKey(typeFacts annotator_dto.TypeFacts) string {
	if typeFacts == nil {
		return ""
	}
	return typeFacts.TypeFactsKey()
}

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

package registry_domain_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/persistence"
	"piko.sh/piko/internal/registry/registry_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	supersessionArtefactID  = "app/components/pp-button.pkc"
	supersessionBlobBackend = "local_disk_cache"
	supersessionCompiledID  = "compiled_js"
)

type supersessionProcess struct {
	blobs        registry_domain.BlobStore
	walDirectory string
	shared       bool
}

type sharedRegistryStore struct {
	registry_domain.MetadataStore
}

func (p supersessionProcess) generator(t *testing.T, body func(registry_domain.RegistryService)) {
	t.Helper()
	p.run(t, body,
		registry_domain.WithDefaultBuildIdentity("unversioned", "build-hash"),
		registry_domain.WithDefaultVariantOrigin(registry_dto.VariantOriginBuild))
}

func (p supersessionProcess) devServer(t *testing.T, body func(registry_domain.RegistryService)) {
	t.Helper()
	p.run(t, body, registry_domain.WithDefaultVariantOrigin(registry_dto.VariantOriginRuntime))
}

func (p supersessionProcess) run(t *testing.T, body func(registry_domain.RegistryService), options ...registry_domain.RegistryServiceOption) {
	t.Helper()
	provider := persistence.NewProvider(persistence.Config{
		Persistence: &persistence.PersistenceProviderConfig{WALDir: p.walDirectory, Enabled: true},
	})
	require.NoError(t, provider.Connect(context.Background()))
	defer func() { require.NoError(t, provider.Close(context.Background())) }()

	factory, err := provider.RegistryDALFactory()
	require.NoError(t, err)
	dal, err := factory.NewRegistryDAL()
	require.NoError(t, err)
	store, ok := dal.(registry_domain.MetadataStore)
	require.True(t, ok)
	if p.shared {
		store = sharedRegistryStore{MetadataStore: store}
	}

	service := registry_domain.NewRegistryService(store,
		map[string]registry_domain.BlobStore{supersessionBlobBackend: p.blobs}, nil, nil, options...)
	body(service)
}

func newSupersessionProcess(t *testing.T) supersessionProcess {
	t.Helper()
	return supersessionProcess{blobs: registry_adapters.NewMockBlobStore(), walDirectory: t.TempDir(), shared: false}
}

func supersessionProfiles() []registry_dto.NamedProfile {
	var dependencies registry_dto.Dependencies
	dependencies.Add("source")
	return []registry_dto.NamedProfile{{Name: supersessionCompiledID, Profile: registry_dto.DesiredProfile{DependsOn: dependencies}}}
}

func writeSource(t *testing.T, service registry_domain.RegistryService, content []byte) {
	t.Helper()
	_, err := service.UpsertArtefact(t.Context(), supersessionArtefactID, "components/pp-button.pkc",
		bytes.NewReader(content), supersessionBlobBackend, supersessionProfiles())
	require.NoError(t, err)
}

func compileFrom(t *testing.T, service registry_domain.RegistryService, content []byte) {
	t.Helper()
	compiled := append([]byte("compiled:"), content...)
	storageKey := "generated/components/pp-button_" + registry_domain.ContentHash(compiled)[:16] + ".js"
	blobStore, err := service.GetBlobStore(supersessionBlobBackend)
	require.NoError(t, err)
	require.NoError(t, blobStore.Put(t.Context(), storageKey, bytes.NewReader(compiled)))
	_, err = service.AddVariant(t.Context(), supersessionArtefactID, &registry_dto.Variant{
		CreatedAt:        time.Now().UTC(),
		VariantID:        supersessionCompiledID,
		StorageKey:       storageKey,
		StorageBackendID: supersessionBlobBackend,
		MimeType:         "application/javascript",
		ContentHash:      registry_domain.ContentHash(compiled),
		SizeBytes:        int64(len(compiled)),
		Status:           registry_dto.VariantStatusReady,
		Kind:             registry_dto.KindDerived,
		Transform: registry_dto.VariantTransform{
			ParentVariantID:   "source",
			ParentContentHash: registry_domain.ContentHash(content),
		},
	})
	require.NoError(t, err)
}

func readArtefact(t *testing.T, service registry_domain.RegistryService) *registry_dto.ArtefactMeta {
	t.Helper()
	artefact, err := service.GetArtefact(t.Context(), supersessionArtefactID)
	require.NoError(t, err)
	return artefact
}

func assertNoVariantFrom(t *testing.T, artefact *registry_dto.ArtefactMeta, content []byte) {
	t.Helper()
	hash := registry_domain.ContentHash(content)
	for _, variant := range artefact.ActualVariants {
		assert.NotEqual(t, hash, variant.ContentHash,
			"variant %q (producer %d, release %q) still holds the superseded source",
			variant.VariantID, variant.Producer, variant.BuildRelease)
		assert.NotEqual(t, hash, variant.Transform.ParentContentHash,
			"variant %q (producer %d, release %q) is still derived from the superseded source",
			variant.VariantID, variant.Producer, variant.BuildRelease)
	}
}

func TestPrepareVariantList_PreservesOtherReleaseLayers(t *testing.T) {
	t.Parallel()

	existing := []registry_dto.Variant{
		{
			VariantID:        "br",
			StorageKey:       "generated/sitemap_old_runtime.br",
			StorageBackendID: "local_disk_cache",
			BuildRelease:     "",
			Producer:         registry_dto.ProducerRuntime,
			Status:           registry_dto.VariantStatusReady,
		},
		{
			VariantID:        "br",
			StorageKey:       "generated/sitemap_rel1.br",
			StorageBackendID: "local_disk_cache",
			BuildRelease:     "rel-1",
			Producer:         registry_dto.ProducerBuild,
			Status:           registry_dto.VariantStatusReady,
		},
	}

	replacement := &registry_dto.Variant{
		VariantID:        "br",
		StorageKey:       "generated/sitemap_new_runtime.br",
		StorageBackendID: "local_disk_cache",
		BuildRelease:     "",
		Producer:         registry_dto.ProducerRuntime,
	}

	finalVariants, replacedStorageKey, found := registry_domain.PrepareVariantList(t.Context(), existing, replacement)

	require.True(t, found, "must report the replaced runtime variant")
	assert.Equal(t, "generated/sitemap_old_runtime.br", replacedStorageKey,
		"must decrement only the replaced runtime variant, never the immutable release layer")
	require.Len(t, finalVariants, 2, "must preserve the immutable release variant alongside the new runtime variant")
	assert.Equal(t, "rel-1", finalVariants[0].BuildRelease)
	assert.Equal(t, "generated/sitemap_rel1.br", finalVariants[0].StorageKey)
	assert.Equal(t, "", finalVariants[1].BuildRelease)
	assert.Equal(t, "generated/sitemap_new_runtime.br", finalVariants[1].StorageKey)
}

func TestPrepareVariantList_FirstRuntimeVariantDoesNotReplaceReleaseLayer(t *testing.T) {
	t.Parallel()

	existing := []registry_dto.Variant{
		{
			VariantID:        "br",
			StorageKey:       "generated/sitemap_rel1.br",
			StorageBackendID: "local_disk_cache",
			BuildRelease:     "rel-1",
			Producer:         registry_dto.ProducerBuild,
			Status:           registry_dto.VariantStatusReady,
		},
	}

	runtimeVariant := &registry_dto.Variant{
		VariantID:        "br",
		StorageKey:       "generated/sitemap_runtime.br",
		StorageBackendID: "local_disk_cache",
		BuildRelease:     "",
		Producer:         registry_dto.ProducerRuntime,
	}

	finalVariants, replacedStorageKey, found := registry_domain.PrepareVariantList(t.Context(), existing, runtimeVariant)

	assert.False(t, found, "must not report replacement of another release layer's variant")
	assert.Empty(t, replacedStorageKey)
	require.Len(t, finalVariants, 2)
}

func TestPlanSourceWrite_RuntimeWriteLeavesReleaseLayers(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source", StorageKey: "source/rel1.xml", BuildRelease: "rel-1", Producer: registry_dto.ProducerBuild},
			{VariantID: "source", StorageKey: "source/runtime-old.xml", Producer: registry_dto.ProducerRuntime},
		},
	}
	newSource := &registry_dto.Variant{
		VariantID:  "source",
		StorageKey: "source/runtime-new.xml",
		Origin:     registry_dto.VariantOriginRuntime,
		Producer:   registry_dto.ProducerRuntime,
	}

	variants, superseded := registry_domain.PlanSourceWrite(t.Context(), artefact, newSource, false)

	require.Len(t, superseded, 1, "a runtime write replaces only the runtime source")
	assert.Equal(t, "source/runtime-old.xml", superseded[0].StorageKey)
	require.Len(t, variants, 2)
	assert.Equal(t, "source/runtime-new.xml", variants[0].StorageKey)
	assert.Equal(t, "source/rel1.xml", variants[1].StorageKey,
		"a runtime write must not remove or release an immutable release layer's source")
}

func TestPlanSourceWrite_BuildWriteSupersedesOtherLayers(t *testing.T) {
	t.Parallel()

	var dependencies registry_dto.Dependencies
	dependencies.Add("source")
	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{{Name: "minified", Profile: registry_dto.DesiredProfile{DependsOn: dependencies}}},
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source", StorageKey: "source/build-old", BuildRelease: "rel-2", Producer: registry_dto.ProducerBuild},
			{VariantID: "minified", StorageKey: "min/build-old", BuildRelease: "rel-2", Producer: registry_dto.ProducerBuild, Status: registry_dto.VariantStatusReady},
			{VariantID: "source", StorageKey: "source/runtime", Producer: registry_dto.ProducerRuntime},
			{VariantID: "minified", StorageKey: "min/runtime", Producer: registry_dto.ProducerRuntime, Status: registry_dto.VariantStatusReady},
			{VariantID: "source", StorageKey: "source/rel1", BuildRelease: "rel-1", Producer: registry_dto.ProducerBuild},
		},
	}
	newSource := &registry_dto.Variant{
		VariantID:    "source",
		StorageKey:   "source/build-new",
		BuildRelease: "rel-2",
		Origin:       registry_dto.VariantOriginBuild,
		Producer:     registry_dto.ProducerBuild,
	}

	variants, superseded := registry_domain.PlanSourceWrite(t.Context(), artefact, newSource, true)

	assert.ElementsMatch(t, []string{"source/build-old", "source/runtime", "min/runtime", "source/rel1"}, storageKeys(superseded))
	require.Len(t, variants, 2)
	assert.Equal(t, "source/build-new", variants[0].StorageKey)
	assert.Equal(t, "min/build-old", variants[1].StorageKey)
	assert.Equal(t, registry_dto.VariantStatusStale, variants[1].Status,
		"the build layer's dependants are kept stale for the compiler to rebuild")
}

func TestPlanSourceWrite_BuildWriteIntoASharedStoreKeepsOtherLayers(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source", StorageKey: "source/build-old", BuildRelease: "rel-2", Producer: registry_dto.ProducerBuild},
			{VariantID: "source", StorageKey: "source/runtime", Producer: registry_dto.ProducerRuntime},
			{VariantID: "source", StorageKey: "source/rel1", BuildRelease: "rel-1", Producer: registry_dto.ProducerBuild},
		},
	}
	newSource := &registry_dto.Variant{
		VariantID:    "source",
		StorageKey:   "source/build-new",
		BuildRelease: "rel-2",
		Origin:       registry_dto.VariantOriginBuild,
		Producer:     registry_dto.ProducerBuild,
	}

	variants, superseded := registry_domain.PlanSourceWrite(t.Context(), artefact, newSource, false)

	assert.Equal(t, []string{"source/build-old"}, storageKeys(superseded),
		"a build write into a shared store replaces only its own layer's source")
	assert.Equal(t, []string{"source/build-new", "source/runtime", "source/rel1"}, storageKeys(variants))
}

func TestIsSourceWriteNoOp(t *testing.T) {
	t.Parallel()

	buildSource := registry_dto.Variant{VariantID: "source", StorageKey: "source/a", BuildRelease: "rel-1", Producer: registry_dto.ProducerBuild}
	runtimeSource := registry_dto.Variant{VariantID: "source", StorageKey: "source/b", Producer: registry_dto.ProducerRuntime}
	buildWrite := func(key string) *registry_dto.Variant {
		return &registry_dto.Variant{VariantID: "source", StorageKey: key, BuildRelease: "rel-1", Origin: registry_dto.VariantOriginBuild}
	}
	runtimeWrite := func(key string) *registry_dto.Variant {
		return &registry_dto.Variant{VariantID: "source", StorageKey: key, Origin: registry_dto.VariantOriginRuntime}
	}

	onlyBuild := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{buildSource}}
	both := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{buildSource, runtimeSource}}

	assert.False(t, registry_domain.IsSourceWriteNoOp(nil, buildWrite("source/a"), true))
	assert.True(t, registry_domain.IsSourceWriteNoOp(onlyBuild, buildWrite("source/a"), true))
	assert.False(t, registry_domain.IsSourceWriteNoOp(onlyBuild, buildWrite("source/c"), true))
	assert.False(t, registry_domain.IsSourceWriteNoOp(both, buildWrite("source/a"), true),
		"a build write still has a runtime layer to supersede")
	assert.False(t, registry_domain.IsSourceWriteNoOp(both, buildWrite("source/b"), true),
		"a build write equal to the runtime edit must still take ownership of the source")
	assert.True(t, registry_domain.IsSourceWriteNoOp(onlyBuild, runtimeWrite("source/a"), true),
		"a runtime write of the served content adds nothing")
	assert.True(t, registry_domain.IsSourceWriteNoOp(both, runtimeWrite("source/b"), true))
	assert.False(t, registry_domain.IsSourceWriteNoOp(both, runtimeWrite("source/a"), true))
	assert.True(t, registry_domain.IsSourceWriteNoOp(both, buildWrite("source/a"), false),
		"a build write into a shared store has no other layer to remove")
	assert.False(t, registry_domain.IsSourceWriteNoOp(both, buildWrite("source/b"), false))
}

func TestVariantInputFingerprint_UsesTheActiveSource(t *testing.T) {
	t.Parallel()

	var dependencies registry_dto.Dependencies
	dependencies.Add("source")
	profile := registry_dto.NamedProfile{Name: "minified", Profile: registry_dto.DesiredProfile{DependsOn: dependencies}}
	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{profile},
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source", ContentHash: "build-hash", BuildRelease: "rel-1", Producer: registry_dto.ProducerBuild},
			{VariantID: "source", ContentHash: "runtime-hash", Producer: registry_dto.ProducerRuntime},
		},
	}

	got := registry_domain.VariantInputFingerprint(artefact, &registry_dto.Variant{VariantID: "minified"})

	assert.Equal(t, registry_dto.ComputeVariantFingerprint("runtime-hash", &profile.Profile), got,
		"a variant is built from the source the registry serves, which is the runtime one")
}

func TestRegenerateSupersedesTheSourceAnEarlierDevRunStored(t *testing.T) {
	t.Parallel()

	process := newSupersessionProcess(t)
	generated := []byte(".button{color:red}")
	editedWhileRunning := []byte(".button{color:green}")
	regenerated := []byte(".button{color:blue}")

	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, generated)
		compileFrom(t, service, generated)
	})
	process.devServer(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, editedWhileRunning)
		compileFrom(t, service, editedWhileRunning)
	})
	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, regenerated)
	})

	process.devServer(t, func(service registry_domain.RegistryService) {
		artefact := readArtefact(t, service)

		source := artefact.SelectVariant("source", "")
		require.NotNil(t, source)
		assert.Equal(t, registry_domain.ContentHash(regenerated), source.ContentHash,
			"the restarted dev server must serve the regenerated source")
		assert.Nil(t, artefact.SelectVariant(supersessionCompiledID, ""),
			"no compiled variant matches the regenerated source until the compiler rebuilds it")
		assertNoVariantFrom(t, artefact, editedWhileRunning)
	})
}

func TestRegenerateOfTheRunningEditLeavesOneSource(t *testing.T) {
	t.Parallel()

	process := newSupersessionProcess(t)
	generated := []byte(".button{color:red}")
	editedWhileRunning := []byte(".button{color:green}")

	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, generated)
	})
	process.devServer(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, editedWhileRunning)
	})
	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, editedWhileRunning)
	})

	process.devServer(t, func(service registry_domain.RegistryService) {
		artefact := readArtefact(t, service)
		var sources []registry_dto.Variant
		for _, variant := range artefact.ActualVariants {
			if variant.VariantID == "source" {
				sources = append(sources, variant)
			}
		}
		require.Len(t, sources, 1, "exactly one source variant may own the artefact")
		assert.Equal(t, registry_domain.ContentHash(editedWhileRunning), sources[0].ContentHash)
		assert.Equal(t, registry_dto.ProducerBuild, sources[0].Producer)
		assert.Equal(t, "unversioned", sources[0].BuildRelease)
	})
}

func TestRegenerateSupersedesAnEarlierReleaseLayer(t *testing.T) {
	t.Parallel()

	process := newSupersessionProcess(t)
	earlier := []byte(".button{color:red}")
	later := []byte(".button{color:blue}")

	process.run(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, earlier)
		compileFrom(t, service, earlier)
	}, registry_domain.WithDefaultBuildIdentity("rev-1", "hash-1"),
		registry_domain.WithDefaultVariantOrigin(registry_dto.VariantOriginBuild))
	process.run(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, later)
		compileFrom(t, service, later)
	}, registry_domain.WithDefaultBuildIdentity("rev-2", "hash-2"),
		registry_domain.WithDefaultVariantOrigin(registry_dto.VariantOriginBuild))

	process.devServer(t, func(service registry_domain.RegistryService) {
		artefact := readArtefact(t, service)
		assertNoVariantFrom(t, artefact, earlier)
		for _, variant := range artefact.ActualVariants {
			assert.Equal(t, "rev-2", variant.BuildRelease, "variant %q", variant.VariantID)
		}
	})
}

func TestDevEditKeepsTheBuildLayerIntact(t *testing.T) {
	t.Parallel()

	process := newSupersessionProcess(t)
	generated := []byte(".button{color:red}")
	editedWhileRunning := []byte(".button{color:green}")

	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, generated)
	})
	process.devServer(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, editedWhileRunning)
	})

	process.devServer(t, func(service registry_domain.RegistryService) {
		artefact := readArtefact(t, service)
		source := artefact.SelectVariant("source", "")
		require.NotNil(t, source)
		assert.Equal(t, registry_domain.ContentHash(editedWhileRunning), source.ContentHash)

		var buildSources int
		for _, variant := range artefact.ActualVariants {
			if variant.VariantID == "source" && variant.Producer == registry_dto.ProducerBuild {
				buildSources++
				assert.Equal(t, registry_domain.ContentHash(generated), variant.ContentHash)
			}
		}
		assert.Equal(t, 1, buildSources, "the runtime write must not remove the build source")
	})
}

func TestHoldsUnchangedSourceDoesNotSkipTakingOverADevEdit(t *testing.T) {
	t.Parallel()

	process := newSupersessionProcess(t)
	generated := []byte(".button{color:red}")
	editedWhileRunning := []byte(".button{color:green}")

	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, generated)
		assert.True(t, registry_domain.HoldsUnchangedSource(readArtefact(t, service), generated, supersessionProfiles()),
			"an artefact owned by the build with the same content is unchanged")
	})
	process.devServer(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, editedWhileRunning)
	})

	process.generator(t, func(service registry_domain.RegistryService) {
		artefact := readArtefact(t, service)
		assert.False(t, registry_domain.HoldsUnchangedSource(artefact, editedWhileRunning, supersessionProfiles()),
			"the runtime edit is not the build's source, so the regenerate must write it")
		assert.False(t, registry_domain.HoldsUnchangedSource(artefact, generated, supersessionProfiles()),
			"the build source is shadowed by the runtime edit, so the regenerate must write it")
	})
}

func TestRegenerateIntoASharedStoreKeepsTheRuntimeLayer(t *testing.T) {
	t.Parallel()

	process := newSupersessionProcess(t)
	process.shared = true
	generated := []byte(".button{color:red}")
	editedWhileRunning := []byte(".button{color:green}")
	regenerated := []byte(".button{color:blue}")

	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, generated)
	})
	process.devServer(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, editedWhileRunning)
	})
	process.generator(t, func(service registry_domain.RegistryService) {
		writeSource(t, service, regenerated)
	})

	process.devServer(t, func(service registry_domain.RegistryService) {
		artefact := readArtefact(t, service)
		source := artefact.SelectVariant("source", "")
		require.NotNil(t, source)
		assert.Equal(t, registry_domain.ContentHash(editedWhileRunning), source.ContentHash,
			"the runtime edit in a shared store must survive a build write")

		var buildHashes []string
		for _, variant := range artefact.ActualVariants {
			if variant.VariantID == "source" && variant.Producer == registry_dto.ProducerBuild {
				buildHashes = append(buildHashes, variant.ContentHash)
			}
		}
		assert.Equal(t, []string{registry_domain.ContentHash(regenerated)}, buildHashes,
			"the build write still replaces its own layer's source")
	})
}

func storageKeys(variants []registry_dto.Variant) []string {
	keys := make([]string, 0, len(variants))
	for i := range variants {
		keys = append(keys, variants[i].StorageKey)
	}
	return keys
}

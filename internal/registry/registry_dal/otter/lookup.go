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

package otter

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"slices"

	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

// artefactReader queries the cache and indexes under the same read or transaction lock.
type artefactReader struct {
	cache  cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta]
	parent *DAL
}

func (r artefactReader) GetArtefact(ctx context.Context, id string) (*registry_dto.ArtefactMeta, error) {
	meta, found, err := r.lookup(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, registry_domain.ErrArtefactNotFound
	}
	return meta.Clone(), nil
}

func (r artefactReader) GetMultipleArtefacts(ctx context.Context, ids []string) ([]*registry_dto.ArtefactMeta, error) {
	return r.collect(ctx, slices.Values(ids), len(ids))
}

func (r artefactReader) ListAllArtefactIDs(ctx context.Context) ([]string, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	ids := make([]string, 0, r.cache.EstimatedSize())
	for key := range r.cache.Keys() {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		ids = append(ids, key)
	}
	return ids, nil
}

func (r artefactReader) SearchArtefacts(ctx context.Context, query registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
	ctx, l := logger_domain.From(ctx, log)
	if query.RawRediSearchQuery != "" {
		l.Warn(ctx, "RawRediSearchQuery not supported by otter DAL, ignoring")
	}
	var matched map[string]struct{}
	for key, value := range query.SimpleTagQuery {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		ids := r.parent.tagIndex.Get(key + tagKeySeparator + value)
		if matched == nil {
			matched = ids
		} else {
			maps.DeleteFunc(matched, func(id string, _ struct{}) bool {
				_, found := ids[id]
				return !found
			})
		}
		if len(matched) == 0 {
			break
		}
	}
	return r.collect(ctx, maps.Keys(matched), len(matched))
}

func (r artefactReader) SearchArtefactsByTagValues(ctx context.Context, key string, values []string) ([]*registry_dto.ArtefactMeta, error) {
	matched := make(map[string]struct{})
	for _, value := range values {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		maps.Copy(matched, r.parent.tagIndex.Get(key+tagKeySeparator+value))
	}
	return r.collect(ctx, maps.Keys(matched), len(matched))
}

func (r artefactReader) FindArtefactByVariantStorageKey(ctx context.Context, key string) (*registry_dto.ArtefactMeta, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	id, found := r.parent.variantKeyIndex[key]
	if !found {
		return nil, registry_domain.ErrArtefactNotFound
	}
	return r.GetArtefact(ctx, id)
}

func (r artefactReader) lookup(ctx context.Context, id string) (*registry_dto.ArtefactMeta, bool, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, false, err
	}
	meta, found, err := r.cache.GetIfPresent(ctx, id)
	if err != nil {
		return nil, false, fmt.Errorf("reading artefact %q: %w", id, err)
	}
	if found && (meta == nil || meta.ID != id) {
		return nil, false, fmt.Errorf("%w: inconsistent artefact identity for %q", errInvalidRecovery, id)
	}
	return meta, found, nil
}

func (r artefactReader) collect(ctx context.Context, ids iter.Seq[string], count int) ([]*registry_dto.ArtefactMeta, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	results := make([]*registry_dto.ArtefactMeta, 0, min(count, r.cache.EstimatedSize()))
	for id := range ids {
		meta, found, err := r.lookup(ctx, id)
		if err != nil {
			return nil, err
		}
		if found {
			results = append(results, meta.Clone())
		}
	}
	return results, nil
}

// indexVariant keeps the common single-owner case inline. A shared key has
// one preferred owner and a set of other owners to promote on removal.
func (d *DAL) indexVariant(key, id string) {
	if previous, found := d.variantKeyIndex[key]; found && previous != id {
		others := d.sharedVariants[key]
		if others == nil {
			others = make(map[string]struct{})
			d.sharedVariants[key] = others
		}
		delete(others, id)
		others[previous] = struct{}{}
	}
	d.variantKeyIndex[key] = id
}

func (d *DAL) removeVariant(key, id string) {
	others := d.sharedVariants[key]
	if d.variantKeyIndex[key] == id {
		delete(d.variantKeyIndex, key)
		for next := range others {
			d.variantKeyIndex[key] = next
			delete(others, next)
			break
		}
	} else {
		delete(others, id)
	}
	if len(others) == 0 {
		delete(d.sharedVariants, key)
	}
}

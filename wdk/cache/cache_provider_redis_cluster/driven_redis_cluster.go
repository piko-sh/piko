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

package cache_provider_redis_cluster

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/wdk/cache"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/piko/wdk/logger"
)

const (
	// scanBatchSize is the number of keys to fetch in each Redis SCAN call.
	scanBatchSize = 100

	// logKeyField is the attribute key used when logging Redis keys.
	logKeyField = "key"

	// errFmtEncodeKey is the format string used when key encoding fails.
	errFmtEncodeKey = "failed to encode key: %w"
)

// RedisClusterAdapter implements the ProviderPort using a Redis Cluster client. It
// supports generics by encoding keys to strings and using a type-driven EncodingRegistry
// for values.
//
// Cluster constraints:
//   - Multi-key operations (MGET, MSET) only work if all keys hash to the same slot.
//   - Tag operations use hash tags {...} to ensure same-slot placement.
//   - WATCH/MULTI/EXEC transactions are scoped to single nodes via hash tags.
//   - Some operations may be slower due to cross-node coordination.
type RedisClusterAdapter[K comparable, V any] struct {
	// expiryCalculator calculates expiry durations for each key; optional.
	expiryCalculator cache.ExpiryCalculator[K, V]

	// refreshCalculator calculates when entries become eligible for background refresh;
	// optional.
	refreshCalculator cache.RefreshCalculator[K, V]

	// registry stores the encoding registry used to encode values.
	registry *cache.EncodingRegistry

	// client is the Redis Cluster client used for cluster operations.
	client *redis.ClusterClient

	// keyRegistry handles complex key types; defaults to fmt.Sprintf if nil.
	keyRegistry *cache.EncodingRegistry

	// schema defines the search schema for this cache; nil means search is off.
	schema *cache.SearchSchema

	// sf deduplicates concurrent loads for the same key.
	sf singleflight.Group

	// namespace is the prefix added to all keys in Redis.
	namespace string

	// indexName is the RediSearch index name for this namespace.
	indexName string

	// ttl is the default time-to-live for cache entries.
	ttl time.Duration

	// operationTimeout is the maximum duration for Redis operations; 0 means no limit.
	operationTimeout time.Duration

	// atomicOperationTimeout is the maximum duration for WATCH/MULTI/EXEC operations.
	atomicOperationTimeout time.Duration

	// bulkOperationTimeout is the timeout for bulk operations such as MGET, MSET, and
	// pipelines.
	bulkOperationTimeout time.Duration

	// flushTimeout is the timeout for InvalidateAll flush operations.
	flushTimeout time.Duration

	// searchTimeout is the time limit for FT.SEARCH operations.
	searchTimeout time.Duration

	// maxComputeRetries is the maximum number of retries for optimistic locking in Compute
	// methods.
	maxComputeRetries int

	// indexMu serialises lazy creation and teardown of the search index and guards
	// indexCreated.
	indexMu sync.Mutex

	// vectorSkipWarning ensures skipped VECTOR fields are reported once per adapter rather
	// than on every index rebuild.
	vectorSkipWarning sync.Once

	// If true and no namespace is set, InvalidateAll uses FLUSHDB. If false, InvalidateAll
	// is blocked without a namespace for safety.
	allowUnsafeFLUSHDB bool

	// indexCreated indicates whether the search index has been created.
	indexCreated bool

	// perEntry records that the cache was built with PerEntryExpiration, so a write without
	// a TTL keeps the key's current TTL instead of applying a default one.
	perEntry bool
}

var (
	_ cache.ProviderPort[any, any] = (*RedisClusterAdapter[any, any])(nil)
)

// encodeKey converts a key of type K to a Redis key string.
//
// Takes key (K) which is the cache key to encode.
//
// Returns string which is the encoded Redis key with optional namespace.
// Returns error when no encoder is registered or marshalling fails.
func (a *RedisClusterAdapter[K, V]) encodeKey(key K) (string, error) {
	return cache_domain.EncodeKey(key, a.namespace, a.keyRegistry)
}

// decodeKey converts a Redis key string back to a key of type K.
//
// Takes keyString (string) which is the Redis key to decode.
//
// Returns K which is the decoded key value.
// Returns error when the namespace prefix is missing, decoding fails, or type assertion
// fails.
func (a *RedisClusterAdapter[K, V]) decodeKey(keyString string) (K, error) {
	return cache_domain.DecodeKey[K](keyString, a.namespace, a.keyRegistry)
}

// GetIfPresent retrieves a value from the cache if it exists, without blocking or
// loading. When SearchSchema is configured, reads from JSON storage.
//
// A cancelled or expired context returns its error before work begins.
//
// Takes key (K) which identifies the cache entry to retrieve.
//
// Returns V which is the cached value, or the zero value if not found.
// Returns bool which indicates whether the key was present in the cache.
// Returns error when the operation fails (e.g. network error).
func (a *RedisClusterAdapter[K, V]) GetIfPresent(ctx context.Context, key K) (V, bool, error) {
	if err := ctx.Err(); err != nil {
		return *new(V), false, err
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.operationTimeout, fmt.Errorf("redis cluster GetIfPresent exceeded %s timeout", a.operationTimeout))
	defer cancel()

	keyString, err := a.encodeKey(key)
	if err != nil {
		return *new(V), false, fmt.Errorf(errFmtEncodeKey, err)
	}

	if a.needsJSONStorage() {
		return a.getJSONValue(timeoutCtx, keyString)
	}

	value, err := a.client.Get(timeoutCtx, keyString).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return *new(V), false, nil
		}
		return *new(V), false, fmt.Errorf("redis cluster get failed: %w", err)
	}

	var v V
	encoder, err := a.registry.GetByType(reflect.TypeOf(v))
	if err != nil {
		return *new(V), false, fmt.Errorf("failed to find encoder for type: %w", err)
	}

	unmarshalled, err := encoder.UnmarshalAny(value)
	if err != nil {
		return *new(V), false, fmt.Errorf("failed to unmarshal value from Redis Cluster: %w", err)
	}

	result, ok := unmarshalled.(V)
	if !ok {
		return *new(V), false, fmt.Errorf("type assertion failed after unmarshal for key %q", keyString)
	}

	return result, true, nil
}

// Get retrieves a value from the cache, loading it via the provided loader if not
// present.
//
// Takes key (K) which identifies the cache entry to retrieve.
// Takes loader (Loader[K, V]) which loads the value on cache miss.
//
// Returns V which is the cached or newly loaded value.
// Returns error when key encoding fails, the loader fails, or type assertion fails.
func (a *RedisClusterAdapter[K, V]) Get(ctx context.Context, key K, loader cache.Loader[K, V]) (V, error) {
	keyString, err := a.encodeKey(key)
	if err != nil {
		return *new(V), fmt.Errorf(errFmtEncodeKey, err)
	}

	result, err, _ := a.sf.Do(keyString, func() (any, error) {
		if v, ok, getErr := a.GetIfPresent(ctx, key); getErr != nil {
			return nil, getErr
		} else if ok {
			return v, nil
		}

		loadedVal, loadErr := loader.Load(ctx, key)
		if loadErr != nil {
			return nil, loadErr
		}

		if setErr := a.Set(ctx, key, loadedVal); setErr != nil {
			return nil, setErr
		}
		return loadedVal, nil
	})

	if err != nil {
		return *new(V), err
	}
	value, ok := result.(V)
	if !ok {
		return *new(V), fmt.Errorf("type assertion failed: expected %T, got %T", *new(V), result)
	}
	return value, nil
}

// Set stores a key-value pair in the cache with optional tags for grouped invalidation.
// When a SearchSchema is configured, values are stored as JSON for RediSearch indexing.
//
// A cancelled or expired context returns its error before work begins.
//
// Takes key (K) which identifies the cache entry.
// Takes value (V) which is the data to store.
// Takes tags (...string) which associate the key with groups for bulk removal.
//
// Returns error when the operation fails.
func (a *RedisClusterAdapter[K, V]) Set(ctx context.Context, key K, value V, tags ...string) error {
	ctx, l := logger.From(ctx, log)

	if err := ctx.Err(); err != nil {
		return err
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.operationTimeout, fmt.Errorf("redis cluster Set exceeded %s timeout", a.operationTimeout))
	defer cancel()

	keyString, err := a.encodeKey(key)
	if err != nil {
		return fmt.Errorf(errFmtEncodeKey, err)
	}

	ttl := a.writeExpiry(0, a.defaultWriteTTL(key, value))

	if a.needsJSONStorage() {
		a.indexDocument(timeoutCtx, keyString, value)
		if err := a.applyJSONExpiry(timeoutCtx, keyString, ttl); err != nil {
			return fmt.Errorf("failed to set TTL on JSON document: %w", err)
		}
	} else {
		encoder, err := a.registry.Get(value)
		if err != nil {
			return fmt.Errorf("failed to find encoder for value: %w", err)
		}

		valBytes, err := encoder.MarshalAny(value)
		if err != nil {
			return fmt.Errorf("failed to marshal value for Redis Cluster: %w", err)
		}

		if err := a.client.Set(timeoutCtx, keyString, valBytes, ttl).Err(); err != nil {
			return fmt.Errorf("redis cluster set failed: %w", err)
		}
	}

	if err := addTagsToKey(timeoutCtx, a.client, a.namespace, keyString, tags); err != nil {
		l.Warn(ctx, "Failed to add tags to key", logger.String(logKeyField, keyString), logger.Error(err))
	}

	return nil
}

// SetWithTTL stores a key-value pair with a specific time-to-live duration.
//
// Takes key (K) which is the cache key to store.
// Takes value (V) which is the value to cache.
// Takes ttl (time.Duration) which sets how long the entry stays valid. cache.NoExpiry
// removes any TTL. Other nonpositive values write as Set does.
// Takes tags (...string) which are optional tags to associate with the key.
//
// Returns error when encoding fails, marshalling fails, or the Redis operation fails.
func (a *RedisClusterAdapter[K, V]) SetWithTTL(ctx context.Context, key K, value V, ttl time.Duration, tags ...string) error {
	if ttl <= 0 {
		return a.Set(ctx, key, value, tags...)
	}

	ctx, l := logger.From(ctx, log)

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.operationTimeout, fmt.Errorf("redis cluster SetWithTTL exceeded %s timeout", a.operationTimeout))
	defer cancel()

	keyString, err := a.encodeKey(key)
	if err != nil {
		return fmt.Errorf(errFmtEncodeKey, err)
	}

	if a.needsJSONStorage() {
		a.indexDocument(timeoutCtx, keyString, value)
		if err := a.applyJSONExpiry(timeoutCtx, keyString, a.writeExpiry(ttl, 0)); err != nil {
			return fmt.Errorf("failed to set TTL on JSON document: %w", err)
		}
		if err := addTagsToKey(timeoutCtx, a.client, a.namespace, keyString, tags); err != nil {
			l.Warn(ctx, "Failed to add tags to key", logger.String(logKeyField, keyString), logger.Error(err))
		}
		return nil
	}

	encoder, err := a.registry.Get(value)
	if err != nil {
		l.Warn(ctx, "Failed to find encoder for value", logger.String(logKeyField, keyString), logger.Error(err))
		return fmt.Errorf("encoder not found: %w", err)
	}

	valBytes, err := encoder.MarshalAny(value)
	if err != nil {
		l.Warn(ctx, "Failed to marshal value for Redis Cluster", logger.String(logKeyField, keyString), logger.Error(err))
		return fmt.Errorf("marshal failed: %w", err)
	}

	if err := a.client.Set(timeoutCtx, keyString, valBytes, a.writeExpiry(ttl, 0)).Err(); err != nil {
		l.Warn(ctx, "Redis Cluster Set with TTL failed", logger.String(logKeyField, keyString), logger.Error(err))
		return fmt.Errorf("redis set failed: %w", err)
	}

	if err := addTagsToKey(timeoutCtx, a.client, a.namespace, keyString, tags); err != nil {
		l.Warn(ctx, "Failed to add tags to key", logger.String(logKeyField, keyString), logger.Error(err))
	}

	return nil
}

// prepareBulkSetItem encodes a key-value pair and calculates its TTL.
//
// Takes key (K) which is the cache key to encode.
// Takes value (V) which is the value to marshal for storage.
// Takes defaultTTL (time.Duration) which is the fallback TTL when no expiry calculator is
// configured.
//
// Returns string which is the encoded key.
// Returns []byte which is the marshalled value.
// Returns time.Duration which is the calculated TTL for the entry.
// Returns bool which is true on success, or false if encoding or marshalling fails.
func (a *RedisClusterAdapter[K, V]) prepareBulkSetItem(ctx context.Context, key K, value V, defaultTTL time.Duration) (string, []byte, time.Duration, bool) {
	_, l := logger.From(ctx, log)

	keyString, err := a.encodeKey(key)
	if err != nil {
		l.Warn(ctx, "Failed to encode key in BulkSet, skipping", logger.Error(err))
		return "", nil, 0, false
	}

	encoder, err := a.registry.Get(value)
	if err != nil {
		l.Warn(ctx, "Failed to find encoder for value in BulkSet",
			logger.String(logKeyField, keyString), logger.Error(err))
		return "", nil, 0, false
	}

	valBytes, err := encoder.MarshalAny(value)
	if err != nil {
		l.Warn(ctx, "Failed to marshal value for Redis Cluster in BulkSet",
			logger.String(logKeyField, keyString), logger.Error(err))
		return "", nil, 0, false
	}

	entryTTL := defaultTTL
	if a.expiryCalculator != nil && !a.perEntry {
		entry := cache.Entry[K, V]{
			Key: key, Value: value, SnapshotAtNano: time.Now().UnixNano(),
			Weight:            0,
			ExpiresAtNano:     0,
			RefreshableAtNano: 0,
		}
		entryTTL = a.expiryCalculator.ExpireAfterCreate(entry)
	}

	return keyString, valBytes, entryTTL, true
}

// BulkSet stores multiple key-value pairs in the cache using a pipeline for efficiency.
//
// Takes items (map[K]V) which contains the key-value pairs to store.
// Takes tags (...string) which specifies optional tags to associate with each key.
//
// Returns error when the pipeline execution fails.
func (a *RedisClusterAdapter[K, V]) BulkSet(ctx context.Context, items map[K]V, tags ...string) error {
	ctx, l := logger.From(ctx, log)

	if len(items) == 0 {
		return nil
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.bulkOperationTimeout, fmt.Errorf("redis cluster BulkSet exceeded %s timeout", a.bulkOperationTimeout))
	defer cancel()

	pipe := a.client.Pipeline()

	for key, value := range items {
		if timeoutCtx.Err() != nil {
			return timeoutCtx.Err()
		}

		keyString, valBytes, entryTTL, ok := a.prepareBulkSetItem(ctx, key, value, a.ttl)
		if !ok {
			continue
		}

		pipe.Set(timeoutCtx, keyString, valBytes, a.writeExpiry(0, entryTTL))

		for _, tag := range tags {
			pipe.SAdd(timeoutCtx, tagPrefix+clusterHashTag(a.namespace+tag), keyString)
		}

		if len(tags) > 0 {
			keyTagsKey := keyTagsPrefix + keyString
			tagArgs := make([]any, len(tags))
			for i, tag := range tags {
				tagArgs[i] = tag
			}
			pipe.SAdd(timeoutCtx, keyTagsKey, tagArgs...)
		}
	}

	if _, err := pipe.Exec(timeoutCtx); err != nil {
		l.Warn(ctx, "Failed to execute BulkSet pipeline",
			logger.Int("item_count", len(items)), logger.Error(err))
		return fmt.Errorf("bulk set pipeline failed: %w", err)
	}

	return nil
}

// Invalidate removes a key from the cache and cleans up its tag links.
//
// A cancelled or expired context returns its error before work begins.
//
// Takes key (K) which specifies the cache key to remove.
//
// Returns error when the operation fails.
func (a *RedisClusterAdapter[K, V]) Invalidate(ctx context.Context, key K) error {
	ctx, l := logger.From(ctx, log)

	if err := ctx.Err(); err != nil {
		return err
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.operationTimeout, fmt.Errorf("redis cluster Invalidate exceeded %s timeout", a.operationTimeout))
	defer cancel()

	keyString, err := a.encodeKey(key)
	if err != nil {
		return fmt.Errorf(errFmtEncodeKey, err)
	}

	if err := removeKeyFromTags(timeoutCtx, a.client, a.namespace, keyString); err != nil {
		l.Warn(ctx, "Failed to remove key from tag sets", logger.String(logKeyField, keyString), logger.Error(err))
	}

	if err := a.client.Del(timeoutCtx, keyString).Err(); err != nil {
		return fmt.Errorf("redis cluster del failed: %w", err)
	}

	return nil
}

// decodeValue decodes bytes into a value of type V using the registry.
//
// Takes valBytes ([]byte) which contains the encoded value to decode.
//
// Returns V which is the decoded value.
// Returns error when the encoder cannot be found, unmarshalling fails, or the type
// assertion fails.
func (a *RedisClusterAdapter[K, V]) decodeValue(valBytes []byte) (V, error) {
	return cache_domain.DecodeValue[V](valBytes, a.registry)
}

// encodeValue encodes a value of type V to bytes using the registry.
//
// Takes value (V) which is the value to encode.
//
// Returns []byte which contains the encoded representation.
// Returns error when the encoder cannot be found or encoding fails.
func (a *RedisClusterAdapter[K, V]) encodeValue(value V) ([]byte, error) {
	return cache_domain.EncodeValue(value, a.registry)
}

// bulkEncodeKeys encodes a slice of keys and returns the encoded strings with a reverse
// lookup map.
//
// Takes keys ([]K) which specifies the keys to encode.
//
// Returns []string which contains the encoded string forms of the keys.
// Returns map[string]K which maps each encoded string back to its original key.
func (a *RedisClusterAdapter[K, V]) bulkEncodeKeys(ctx context.Context, keys []K) ([]string, map[string]K) {
	_, l := logger.From(ctx, log)

	keyStrs := make([]string, 0, len(keys))
	keyMap := make(map[string]K, len(keys))
	for _, key := range keys {
		keyString, err := a.encodeKey(key)
		if err != nil {
			l.Warn(ctx, "Failed to encode key in BulkGet, skipping", logger.Error(err))
			continue
		}
		keyStrs = append(keyStrs, keyString)
		keyMap[keyString] = key
	}
	return keyStrs, keyMap
}

// processBulkGetResult handles a single result from a Redis MGET response.
//
// Takes value (any) which is the raw value from the Redis MGET response.
// Takes keyString (string) which identifies the key for logging purposes.
//
// Returns V which is the unmarshalled value on success, or the zero value on failure.
// Returns bool which is true on success, or false to indicate a cache miss.
func (a *RedisClusterAdapter[K, V]) processBulkGetResult(ctx context.Context, value any, keyString string) (V, bool) {
	_, l := logger.From(ctx, log)

	var zero V

	valString, ok := value.(string)
	if !ok {
		l.Warn(ctx, "Unexpected value type from Redis Cluster MGET", logger.String(logKeyField, keyString))
		return zero, false
	}

	encoder, err := a.registry.GetByType(reflect.TypeOf(zero))
	if err != nil {
		l.Warn(ctx, "Failed to find encoder for type", logger.String(logKeyField, keyString), logger.Error(err))
		return zero, false
	}

	unmarshalled, err := encoder.UnmarshalAny([]byte(valString))
	if err != nil {
		l.Warn(ctx, "Failed to unmarshal value from Redis Cluster MGET", logger.String(logKeyField, keyString), logger.Error(err))
		return zero, false
	}

	result, ok := unmarshalled.(V)
	if !ok {
		l.Warn(ctx, "Type assertion failed after unmarshal", logger.String(logKeyField, keyString))
		return zero, false
	}

	return result, true
}

// storeLoadedValues stores loaded values to Redis via pipeline and updates the results
// map.
//
// Takes loaded (map[K]V) which contains the key-value pairs to store.
// Takes results (map[K]V) which receives successfully stored entries.
func (a *RedisClusterAdapter[K, V]) storeLoadedValues(ctx context.Context, loaded map[K]V, results map[K]V) {
	ctx, l := logger.From(ctx, log)

	pipe := a.client.Pipeline()
	for k, v := range loaded {
		keyString, encodeErr := a.encodeKey(k)
		if encodeErr != nil {
			l.Warn(ctx, "Failed to encode key for loaded value, skipping", logger.Error(encodeErr))
			continue
		}

		encoder, marshalErr := a.registry.Get(v)
		if marshalErr != nil {
			l.Warn(ctx, "Failed to find encoder for loaded value", logger.String(logKeyField, keyString), logger.Error(marshalErr))
			continue
		}

		valBytes, marshalErr := encoder.MarshalAny(v)
		if marshalErr != nil {
			l.Warn(ctx, "Failed to marshal loaded value for Redis Cluster", logger.String(logKeyField, keyString), logger.Error(marshalErr))
			continue
		}
		pipe.Set(ctx, keyString, valBytes, a.writeExpiry(0, a.ttl))
		results[k] = v
	}

	if _, err := pipe.Exec(ctx); err != nil {
		l.Warn(ctx, "Failed to execute SET pipeline after bulk load", logger.Error(err))
	}
}

// BulkGet fetches multiple keys in a single operation.
//
// Takes keys ([]K) which specifies the cache keys to retrieve.
// Takes bulkLoader (BulkLoader) which loads values for any keys not found in the cache.
//
// Returns map[K]V which contains the retrieved values keyed by their original keys.
// Returns error when the Redis MGET operation fails or the bulk loader fails.
//
// CLUSTER WARNING: MGET only works efficiently if all keys hash to the same slot. In a
// cluster deployment with randomly distributed keys, this will result in multiple
// round-trips to different nodes, reducing performance. Consider using hash tags in your
// key design if bulk operations are critical.
func (a *RedisClusterAdapter[K, V]) BulkGet(ctx context.Context, keys []K, bulkLoader cache.BulkLoader[K, V]) (map[K]V, error) {
	if len(keys) == 0 {
		return make(map[K]V), nil
	}

	results := make(map[K]V, len(keys))
	keyStrs, keyMap := a.bulkEncodeKeys(ctx, keys)
	if len(keyStrs) == 0 {
		return results, nil
	}

	pipe := a.client.Pipeline()
	getCommands := make([]*redis.StringCmd, len(keyStrs))
	for i, keyString := range keyStrs {
		getCommands[i] = pipe.Get(ctx, keyString)
	}
	_, _ = pipe.Exec(ctx)

	var misses []K
	for i, command := range getCommands {
		keyString := keyStrs[i]
		originalKey := keyMap[keyString]

		value, err := command.Result()
		if err != nil {
			misses = append(misses, originalKey)
			continue
		}

		if result, ok := a.processBulkGetResult(ctx, value, keyString); ok {
			results[originalKey] = result
		} else {
			misses = append(misses, originalKey)
		}
	}

	if len(misses) > 0 {
		loaded, err := bulkLoader.BulkLoad(ctx, misses)
		if err != nil {
			return results, fmt.Errorf("bulk loader failed: %w", err)
		}
		if len(loaded) > 0 {
			a.storeLoadedValues(ctx, loaded, results)
		}
	}

	return results, nil
}

// InvalidateByTags removes all cache entries associated with the given tags.
//
// A cancelled or expired context returns its error before work begins.
//
// Takes tags (...string) which specifies the tags whose entries should be removed.
//
// Returns int which is the number of entries that were invalidated.
// Returns error when the operation fails.
func (a *RedisClusterAdapter[K, V]) InvalidateByTags(ctx context.Context, tags ...string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.bulkOperationTimeout, fmt.Errorf("redis cluster InvalidateByTags exceeded %s timeout", a.bulkOperationTimeout))
	defer cancel()

	count, err := performTagInvalidation(timeoutCtx, a.client, a.namespace, tags)
	if err != nil {
		return 0, fmt.Errorf("failed to invalidate by tags: %w", err)
	}
	return count, nil
}

// flushClusterUnsafe runs FLUSHDB on all master nodes in the Redis Cluster. This deletes
// all keys on all nodes and should only be used in unsafe mode.
//
// Returns error when the FLUSHDB command fails on any master node.
func (a *RedisClusterAdapter[K, V]) flushClusterUnsafe(ctx context.Context) error {
	ctx, l := logger.From(ctx, log)

	l.Warn(ctx, "Executing FLUSHDB on Redis Cluster. ALL keys on ALL nodes will be deleted.",
		logger.Bool("unsafe_mode", true))

	err := a.client.ForEachMaster(ctx, func(ctx context.Context, client *redis.Client) error {
		return client.FlushDB(ctx).Err()
	})
	if err != nil {
		return fmt.Errorf("redis cluster FLUSHDB failed: %w", err)
	}

	return nil
}

// deleteBatch deletes a batch of keys individually via pipeline and returns the number
// deleted. Each key is deleted with a separate DEL command to avoid CROSSSLOT errors in
// cluster mode.
//
// Takes batch ([]string) which contains the keys to delete.
//
// Returns int which is the count of keys deleted, or zero on error.
func (a *RedisClusterAdapter[K, V]) deleteBatch(ctx context.Context, batch []string) int {
	ctx, l := logger.From(ctx, log)

	pipe := a.client.Pipeline()
	for _, key := range batch {
		pipe.Del(ctx, key)
	}
	commands, err := pipe.Exec(ctx)
	if err != nil && !errors.Is(err, redis.Nil) {
		l.Warn(ctx, "Failed to delete batch of keys",
			logger.Int("batch_size", len(batch)), logger.Error(err))
	}
	var deleted int
	for _, command := range commands {
		if intCommand, ok := command.(*redis.IntCmd); ok && intCommand.Val() > 0 {
			deleted++
		}
	}
	return deleted
}

// invalidateByNamespace scans and deletes all keys that match the namespace pattern
// across all master nodes in the Redis cluster.
//
// Returns error when the scan or deletion fails on any master node.
func (a *RedisClusterAdapter[K, V]) invalidateByNamespace(ctx context.Context) error {
	ctx, l := logger.From(ctx, log)

	scanPattern := a.namespace + "*"
	var deletedCount atomic.Int64

	l.Internal(ctx, "Invalidating all keys in namespace across cluster",
		logger.String("namespace", a.namespace),
		logger.String("pattern", scanPattern))

	err := a.client.ForEachMaster(ctx, func(ctx context.Context, client *redis.Client) error {
		scanIterator := client.Scan(ctx, 0, scanPattern, scanBatchSize).Iterator()
		batch := make([]string, 0, scanBatchSize)

		for scanIterator.Next(ctx) {
			batch = append(batch, scanIterator.Val())
			if len(batch) >= scanBatchSize {
				deletedCount.Add(int64(a.deleteBatch(ctx, batch)))
				batch = batch[:0]
			}
		}

		if len(batch) > 0 {
			deletedCount.Add(int64(a.deleteBatch(ctx, batch)))
		}

		return scanIterator.Err()
	})

	l.Internal(ctx, "InvalidateAll completed",
		logger.String("namespace", a.namespace),
		logger.Int("keys_deleted", int(deletedCount.Load())))

	if err != nil {
		return fmt.Errorf("error during SCAN iteration in InvalidateAll: %w", err)
	}

	return nil
}

// InvalidateAll flushes all data from the cluster. If search is enabled, also drops the
// RediSearch index.
//
// A cancelled or expired context returns its error before work begins.
//
// Returns error when the operation fails.
//
// FLUSHDB clears every database on every node in the cluster.
func (a *RedisClusterAdapter[K, V]) InvalidateAll(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.flushTimeout, fmt.Errorf("redis cluster InvalidateAll exceeded %s timeout", a.flushTimeout))
	defer cancel()

	a.dropIndex(timeoutCtx)

	if a.namespace == "" && a.allowUnsafeFLUSHDB {
		return a.flushClusterUnsafe(timeoutCtx)
	}

	if a.namespace == "" {
		return errors.New("InvalidateAll blocked: no namespace configured and AllowUnsafeFLUSHDB is false")
	}

	return a.invalidateByNamespace(timeoutCtx)
}

// BulkRefresh asynchronously refreshes multiple cache entries using the bulk loader.
//
// Takes keys ([]K) which specifies the cache keys to refresh.
// Takes bulkLoader (BulkLoader) which loads the values for the given keys.
//
// Safe for concurrent use. Spawns a goroutine that loads values and updates the cache.
// The goroutine runs independently and logs warnings on failure.
func (a *RedisClusterAdapter[K, V]) BulkRefresh(ctx context.Context, keys []K, bulkLoader cache.BulkLoader[K, V]) {
	ctx, l := logger.From(ctx, log)

	go func() {
		defer goroutine.RecoverPanic(ctx, "cache.redisClusterBulkRefresh")
		loaded, err := bulkLoader.BulkLoad(ctx, keys)
		if err != nil {
			l.Warn(ctx, "Bulk refresh failed", logger.Error(err))
			return
		}
		for k, v := range loaded {
			if setErr := a.Set(ctx, k, v); setErr != nil {
				l.Warn(ctx, "Failed to set refreshed value", logger.Error(setErr))
			}
		}
	}()
}

// Refresh asynchronously refreshes a single cache entry using the provided loader.
//
// Takes key (K) which identifies the cache entry to refresh.
// Takes loader (Loader[K, V]) which loads the fresh value for the given key.
//
// Returns <-chan LoadResult[V] which receives the loaded value or error once the
// background goroutine completes.
//
// Safe for concurrent use. Spawns a goroutine that loads the value and updates the cache.
// The returned channel is closed when the goroutine finishes.
func (a *RedisClusterAdapter[K, V]) Refresh(ctx context.Context, key K, loader cache.Loader[K, V]) <-chan cache.LoadResult[V] {
	ctx, l := logger.From(ctx, log)

	resultChan := make(chan cache.LoadResult[V], 1)
	go func() {
		defer close(resultChan)
		defer goroutine.RecoverPanic(ctx, "cache.redisClusterRefresh")
		value, err := loader.Load(ctx, key)
		if err == nil {
			if setErr := a.Set(ctx, key, value); setErr != nil {
				l.Warn(ctx, "Failed to set refreshed value", logger.Error(setErr))
			}
		}
		resultChan <- cache.LoadResult[V]{Value: value, Err: err}
	}()
	return resultChan
}

// Search performs full-text search across indexed TEXT fields using RediSearch.
//
// When no SearchSchema is configured, returns ErrSearchNotSupported.
//
// Takes query (string) which is the search query to match against TEXT fields.
// Takes opts (*cache.SearchOptions) which contains filters, pagination, and sorting
// settings.
//
// Returns the result containing matching items and total count.
// Returns error if search is not supported or the search fails.
func (a *RedisClusterAdapter[K, V]) Search(ctx context.Context, query string, opts *cache.SearchOptions) (cache.SearchResult[K, V], error) {
	if a.schema == nil {
		return cache.SearchResult[K, V]{}, fmt.Errorf(
			"%w: configure a SearchSchema via Searchable() to enable search",
			cache.ErrSearchNotSupported,
		)
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.searchTimeout, fmt.Errorf("redis cluster Search exceeded %s timeout", a.searchTimeout))
	defer cancel()

	return a.searchWithRediSearch(timeoutCtx, query, opts)
}

// Query performs structured filtering, sorting, and pagination without full-text search.
//
// When no SearchSchema is configured, returns ErrSearchNotSupported.
//
// Takes opts (*cache.QueryOptions) which contains filters, pagination, and sorting
// settings.
//
// Returns the result containing matching items and total count.
// Returns error if search is not supported or the query fails.
func (a *RedisClusterAdapter[K, V]) Query(ctx context.Context, opts *cache.QueryOptions) (cache.SearchResult[K, V], error) {
	if a.schema == nil {
		return cache.SearchResult[K, V]{}, fmt.Errorf(
			"%w: configure a SearchSchema via Searchable() to enable query",
			cache.ErrSearchNotSupported,
		)
	}

	timeoutCtx, cancel := context.WithTimeoutCause(ctx, a.searchTimeout, fmt.Errorf("redis cluster Query exceeded %s timeout", a.searchTimeout))
	defer cancel()

	return a.queryWithRediSearch(timeoutCtx, opts)
}

// SupportsSearch returns true if a SearchSchema was configured for this cache.
//
// Returns bool indicating whether search operations are available.
func (a *RedisClusterAdapter[K, V]) SupportsSearch() bool {
	return a.schema != nil
}

// GetSchema returns the configured search schema for this cache.
//
// Returns *cache.SearchSchema which is the schema, or nil if not searchable.
func (a *RedisClusterAdapter[K, V]) GetSchema() *cache.SearchSchema {
	return a.schema
}

// writeExpiry returns the expiration to pass to a go-redis SET for a write with ttl.
//
// A nonpositive fallback means no expiry. Passing -1 through would tell go-redis to keep
// the old TTL even when the expiry calculator did not request that behaviour.
//
// Takes ttl (time.Duration) which is the TTL the caller asked for.
// Takes fallback (time.Duration) which is the expiration a write without a TTL gets when
// the cache is not built with PerEntryExpiration.
//
// Returns time.Duration which is zero for no expiry, redis.KeepTTL to keep the key's
// current TTL, or a duration of at least one millisecond.
func (a *RedisClusterAdapter[K, V]) writeExpiry(ttl, fallback time.Duration) time.Duration {
	switch {
	case ttl == cache.NoExpiry:
		return 0
	case ttl > 0:
		return max(ttl, time.Millisecond)
	case a.perEntry:
		return redis.KeepTTL
	case fallback <= 0:
		return 0
	}
	return max(fallback, time.Millisecond)
}

// defaultWriteTTL finds the TTL Set gives a key outside PerEntryExpiration. It uses the
// expiry calculator's create TTL when configured, or the default TTL otherwise.
//
// Takes key (K) which identifies the entry.
// Takes value (V) which is the value being written.
//
// Returns time.Duration which is the TTL. Zero means no expiry.
func (a *RedisClusterAdapter[K, V]) defaultWriteTTL(key K, value V) time.Duration {
	if a.expiryCalculator == nil || a.perEntry {
		return a.ttl
	}
	return a.expiryCalculator.ExpireAfterCreate(cache.Entry[K, V]{
		Key:               key,
		Value:             value,
		Weight:            0,
		ExpiresAtNano:     0,
		RefreshableAtNano: 0,
		SnapshotAtNano:    time.Now().UnixNano(),
	})
}

// applyJSONExpiry sets the TTL of a JSON document after JSON.SET wrote it.
//
// Takes keyString (string) which is the document's key.
// Takes expiration (time.Duration) which is a writeExpiry result.
//
// Returns error when the TTL cannot be set.
func (a *RedisClusterAdapter[K, V]) applyJSONExpiry(ctx context.Context, keyString string, expiration time.Duration) error {
	switch {
	case expiration == redis.KeepTTL:
		return nil
	case expiration > 0:
		return a.client.PExpire(ctx, keyString, expiration).Err()
	}
	return a.client.Persist(ctx, keyString).Err()
}

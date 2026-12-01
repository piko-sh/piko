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

package templater_domain

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"slices"

	"piko.sh/json"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// maxPageDataJSONBytes caps the JSON round-trip that backs GetData[T]. Real collection
	// items are a few kilobytes at most; a hard ceiling here prevents a single oversized
	// item from exhausting memory in an interpreted render.
	maxPageDataJSONBytes = 8 << 20

	// logAttrTargetType is the attribute key used across the GetDataReflect diagnostic logs;
	// pulled into a constant to keep the log shape consistent and satisfy revive's
	// add-constant rule.
	logAttrTargetType = "target_type"
)

var (
	// errPageDataTooLarge reports that the streamed JSON encoding of the page data would
	// exceed maxPageDataJSONBytes before it finishes writing.
	errPageDataTooLarge = errors.New("page data exceeds size limit")
)

// boundedWriter accumulates up to limit bytes and returns errPageDataTooLarge once a
// write would push the total over. Used to abort streaming JSON encoders when input is
// oversized.
type boundedWriter struct {
	// buffer collects the bytes accepted so far.
	buffer bytes.Buffer

	// written tracks the cumulative byte count for comparison with limit on each Write.
	written int64

	// limit is the maximum total byte count accepted across all Write calls.
	limit int64
}

var (
	_ io.Writer = (*boundedWriter)(nil)
)

// Write appends data to the buffer when the running total would still fit inside limit.
//
// Takes data ([]byte) which is the chunk the encoder wants to write.
//
// Returns the number of bytes accepted and errPageDataTooLarge when the limit would be
// exceeded.
func (w *boundedWriter) Write(data []byte) (int, error) {
	remaining := w.limit - w.written
	if int64(len(data)) > remaining {
		if remaining > 0 {
			if _, err := w.buffer.Write(data[:remaining]); err != nil {
				return 0, err
			}
			w.written += remaining
		}
		return 0, errPageDataTooLarge
	}
	written, err := w.buffer.Write(data)
	w.written += int64(written)
	return written, err
}

// GetData retrieves the page data from CollectionData and converts it to type T.
//
// Called at runtime by generated code when using piko.GetData[T](r) in the Render
// function of collection page templates. It extracts the "page" key from the root
// collection data map and performs type-safe conversion.
//
// Takes r (*templater_dto.RequestData) which contains the CollectionData map.
//
// Returns T which is the page data converted to the requested type, or the zero value if
// r is nil or conversion fails.
func GetData[T any](r *templater_dto.RequestData) T {
	var zero T
	result, populated := GetDataReflect(r, reflect.TypeFor[T]())
	if !populated {
		return zero
	}
	value, ok := reflect.TypeAssert[T](result)
	if !ok {
		ctx, l := logger_domain.From(requestContext(r), log)
		l.Warn(ctx, "GetData type assertion failed; returning zero value",
			logger_domain.String(logAttrTargetType, reflect.TypeFor[T]().String()),
			logger_domain.String("actual_type", result.Type().String()))
		return zero
	}
	return value
}

// GetDataReflect converts the request's collection page data to the requested Go type.
//
// A nil targetType causes reflection to panic.
//
// Takes r (*templater_dto.RequestData) which contains the CollectionData map.
// Takes targetType (reflect.Type) which is the target instantiated type T.
//
// Returns reflect.Value which holds the page data or the zero value of targetType on
// failure.
// Returns bool which reports whether the conversion succeeded.
func GetDataReflect(r *templater_dto.RequestData, targetType reflect.Type) (reflect.Value, bool) {
	zero := reflect.New(targetType).Elem()
	ctx := requestContext(r)
	pageData, ok := extractPageData(ctx, r, targetType)
	if !ok {
		return zero, false
	}
	return decodePageData(ctx, pageData, targetType, zero)
}

// extractPageData looks up the page entry in the request's collection data and logs
// lookup failures.
//
// Takes r (*templater_dto.RequestData) which carries the collection data.
// Takes targetType (reflect.Type) which is logged for diagnostic context.
//
// Returns any which holds the page entry or nil if missing.
// Returns bool which reports whether the collection map contains the page key, even if
// the entry is nil.
func extractPageData(ctx context.Context, r *templater_dto.RequestData, targetType reflect.Type) (any, bool) {
	_, l := logger_domain.From(ctx, log)
	if r == nil {
		l.Warn(ctx, "GetDataReflect received a nil RequestData",
			logger_domain.String(logAttrTargetType, targetType.String()))
		return nil, false
	}

	collection := r.CollectionData()
	if collection == nil {
		l.Warn(ctx, "RequestData.CollectionData() is nil; Render called without WithCollectionData",
			logger_domain.String(logAttrTargetType, targetType.String()),
			logger_domain.String("url_path", safeURLPath(r)))
		return nil, false
	}

	rootMap, ok := collection.(map[string]any)
	if !ok {
		l.Warn(ctx, "CollectionData is not map[string]any",
			logger_domain.String(logAttrTargetType, targetType.String()),
			logger_domain.String("actual_type", dynamicTypeName(collection)))
		return nil, false
	}

	pageData, exists := rootMap["page"]
	if !exists {
		l.Warn(ctx, "CollectionData has no 'page' key",
			logger_domain.String(logAttrTargetType, targetType.String()),
			logger_domain.Strings("available_keys", collectionKeys(rootMap)))
		return nil, false
	}
	return pageData, true
}

// decodePageData converts the page payload to targetType and reuses values already of
// that type.
//
// Takes pageData (any) which is the value extracted from the "page" slot.
// Takes targetType (reflect.Type) which is the target type.
// Takes zero (reflect.Value) which is returned on every failure path.
//
// Returns reflect.Value which holds the converted payload, or zero on failure.
// Returns bool which reports whether conversion succeeded.
func decodePageData(ctx context.Context, pageData any, targetType reflect.Type, zero reflect.Value) (reflect.Value, bool) {
	if pageData != nil {
		pageValue := reflect.ValueOf(pageData)
		if pageValue.IsValid() && pageValue.Type() == targetType {
			return pageValue, true
		}
	}

	_, l := logger_domain.From(ctx, log)
	pageMap, ok := pageData.(map[string]any)
	if !ok {
		l.Warn(ctx, "'page' value is not map[string]any",
			logger_domain.String(logAttrTargetType, targetType.String()),
			logger_domain.String("actual_page_type", dynamicTypeName(pageData)))
		return zero, false
	}

	encoded, err := marshalBounded(pageMap, maxPageDataJSONBytes)
	if err != nil {
		if errors.Is(err, errPageDataTooLarge) {
			l.Warn(ctx, "Page data exceeds size limit; refusing to unmarshal",
				logger_domain.String(logAttrTargetType, targetType.String()),
				logger_domain.Int("limit_bytes", maxPageDataJSONBytes))
			return zero, false
		}
		l.Warn(ctx, "Marshalling page map failed",
			logger_domain.String(logAttrTargetType, targetType.String()),
			logger_domain.Error(err))
		return zero, false
	}

	result := reflect.New(targetType)
	if err := json.Unmarshal(encoded, result.Interface()); err != nil {
		l.Warn(ctx, "Unmarshalling page map into target type failed",
			logger_domain.String(logAttrTargetType, targetType.String()),
			logger_domain.Error(err))
		return zero, false
	}

	return result.Elem(), true
}

// requestContext returns the context carried by r, or context.Background when r is nil or
// carries no context.
//
// Takes r (*templater_dto.RequestData) which may be nil.
//
// Returns context.Context which is safe to pass to the logger.
func requestContext(r *templater_dto.RequestData) context.Context {
	if r == nil || r.Context() == nil {
		return context.Background()
	}
	return r.Context()
}

// dynamicTypeName returns the dynamic type name of value for diagnostic output.
//
// Takes value (any) which may be nil.
//
// Returns string which is the type name, or "<nil>" when value is nil.
func dynamicTypeName(value any) string {
	valueType := reflect.TypeOf(value)
	if valueType == nil {
		return "<nil>"
	}
	return valueType.String()
}

// safeURLPath returns r.URL().Path when available, or a placeholder when the request has
// no URL (typical in unit tests that build a bare RequestData).
//
// Takes r (*templater_dto.RequestData) which may or may not hold a URL.
//
// Returns the URL path string, or "<nil-url>".
func safeURLPath(r *templater_dto.RequestData) string {
	url := r.URL()
	if url == nil {
		return "<nil-url>"
	}
	return url.Path
}

// collectionKeys extracts the top-level keys of a CollectionData map for inclusion in
// diagnostic log output when the expected "page" key is missing. Keys are sorted for
// deterministic log output.
//
// Takes rootMap (map[string]any) which is the CollectionData map.
//
// Returns the sorted list of keys.
func collectionKeys(rootMap map[string]any) []string {
	keys := make([]string, 0, len(rootMap))
	for key := range rootMap {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// marshalBounded encodes value as JSON into a buffer that aborts encoding when the byte
// budget is exceeded. Streaming through a bounded writer avoids the full-size allocation
// a direct json.Marshal would make on hostile input before size checks run.
//
// Takes value (any) which is the JSON-serialisable payload.
// Takes limitBytes (int) which is the maximum accepted encoded size.
//
// Returns the encoded bytes and nil on success; nil and errPageDataTooLarge when the
// limit is hit mid-stream; nil and the encoder's error otherwise.
func marshalBounded(value any, limitBytes int) ([]byte, error) {
	writer := &boundedWriter{limit: int64(limitBytes), buffer: bytes.Buffer{}, written: 0}
	if err := json.NewEncoder(writer).Encode(value); err != nil {
		if errors.Is(err, errPageDataTooLarge) {
			return nil, errPageDataTooLarge
		}
		return nil, err
	}
	return bytes.TrimRight(writer.buffer.Bytes(), "\n"), nil
}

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

// Package website resolves and validates project configuration for builds and servers.
package website

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"piko.sh/json"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

const (
	// FileName is the file at the project root that supplies the website
	// configuration when no programmatic configuration is given.
	FileName = "config.json"

	// defaultMaxBytes is the default limit on the size of config.json.
	defaultMaxBytes int64 = 1 << 20

	// maxReportedKeys bounds a single warning about unrecognised settings.
	maxReportedKeys = 64

	// maxKeyBytes bounds each complete key path in that warning.
	maxKeyBytes = 512
)

var (
	// ErrInvalid reports invalid inputs or website settings.
	ErrInvalid = errors.New("invalid website configuration")

	// ErrTooLarge is returned when config.json is larger than its limit.
	ErrTooLarge = errors.New("website configuration file is larger than its limit")

	// errInvalidLimit is returned for a non-positive size limit.
	errInvalidLimit = errors.New("website configuration size limit must be positive")
)

// Option adjusts how Resolve reads config.json.
type Option func(*options)

// options controls how Resolve reads config.json.
type options struct {
	// maxBytes is the largest config.json accepted.
	maxBytes int64
}

// WithMaxBytes sets the largest config.json Resolve accepts.
//
// Takes limit (int64) which is the positive size limit in bytes.
//
// Returns Option which sets the limit.
func WithMaxBytes(limit int64) Option {
	return func(settings *options) {
		settings.maxBytes = limit
	}
}

// Resolve validates the programmatic configuration or loads config.json.
//
// A programmatic configuration takes precedence over the file and its size limit. Unknown
// JSON keys produce warnings.
//
// Takes programmatic (*config.WebsiteConfig) which is the configuration passed in code,
// or nil when none was passed.
// Takes projectRoot (safedisk.Sandbox) which contains config.json when programmatic is
// nil.
// Takes modifiers (...Option) which adjust how config.json is read.
//
// Returns config.WebsiteConfig which holds the settings, or the zero value when neither
// source exists.
// Returns error when the file limit is nonpositive, reading or parsing fails, or
// validation fails. An oversized file wraps ErrTooLarge. Invalid settings
// wrap ErrInvalid.
func Resolve(
	ctx context.Context,
	programmatic *config.WebsiteConfig,
	projectRoot safedisk.Sandbox,
	modifiers ...Option,
) (config.WebsiteConfig, error) {
	if err := ctx.Err(); err != nil {
		return config.WebsiteConfig{}, fmt.Errorf("resolving website configuration: %w", err)
	}
	if programmatic != nil {
		if err := Validate(*programmatic); err != nil {
			return config.WebsiteConfig{}, err
		}
		return *programmatic, nil
	}
	if projectRoot == nil {
		return config.WebsiteConfig{}, fmt.Errorf("%w: missing project root", ErrInvalid)
	}
	settings := options{maxBytes: defaultMaxBytes}
	for _, modifier := range modifiers {
		if modifier == nil {
			return config.WebsiteConfig{}, fmt.Errorf("%w: missing modifier", ErrInvalid)
		}
		modifier(&settings)
	}
	if settings.maxBytes <= 0 {
		return config.WebsiteConfig{}, fmt.Errorf("%w: %d", errInvalidLimit, settings.maxBytes)
	}
	data, _, err := projectRoot.ReadFileLimit(FileName, settings.maxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return config.WebsiteConfig{}, nil
	}
	if errors.Is(err, safedisk.ErrFileExceedsLimit) {
		return config.WebsiteConfig{}, fmt.Errorf("reading %s: %w (%d bytes): %w", FileName, ErrTooLarge, settings.maxBytes, err)
	}
	if err != nil {
		return config.WebsiteConfig{}, fmt.Errorf("reading %s: %w", FileName, err)
	}
	if err := ctx.Err(); err != nil {
		return config.WebsiteConfig{}, fmt.Errorf("reading %s: %w", FileName, err)
	}
	var websiteConfig config.WebsiteConfig
	if err := json.Unmarshal(data, &websiteConfig); err != nil {
		return config.WebsiteConfig{}, fmt.Errorf("parsing %s: %w", FileName, err)
	}
	warnUnknownKeys(ctx, data)
	if err := Validate(websiteConfig); err != nil {
		return config.WebsiteConfig{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return websiteConfig, nil
}

// Validate checks locale codes before validating the i18n route strategy.
//
// Takes websiteConfig (config.WebsiteConfig) which is the configuration to check.
//
// Returns error wrapping ErrInvalid and the i18n cause, or nil when the
// configuration is valid.
func Validate(websiteConfig config.WebsiteConfig) error {
	if err := i18n_domain.ValidateLocaleCodes(websiteConfig.I18n.Locales); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := i18n_domain.ValidateRouteStrategy(websiteConfig.I18n.Strategy); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return nil
}

// Fingerprint identifies the configuration used to generate a manifest.
//
// Takes websiteConfig (config.WebsiteConfig) which is the resolved configuration.
//
// Returns string which is the hexadecimal SHA-256 of the configuration's canonical JSON
// encoding, or empty for the empty configuration.
// Returns error when the configuration cannot be encoded.
func Fingerprint(websiteConfig config.WebsiteConfig) (string, error) {
	if reflect.ValueOf(websiteConfig).IsZero() {
		return "", nil
	}
	encoded, err := json.ConfigStd.Marshal(websiteConfig)
	if err != nil {
		return "", fmt.Errorf("encoding the website configuration: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// warnUnknownKeys logs unrecognised keys in config.json.
//
// Takes data ([]byte) which is the content of config.json, already parsed once.
func warnUnknownKeys(ctx context.Context, data []byte) {
	ctx, l := logger_domain.From(ctx, log)
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		l.Warn(ctx, "Could not check for unrecognised website settings", logger_domain.Error(err))
		return
	}
	var unknown []string
	collectUnknownKeys(document, reflect.TypeFor[config.WebsiteConfig](), "", &unknown)
	if len(unknown) == 0 {
		return
	}
	if len(unknown) > maxReportedKeys {
		l.Warn(ctx, "Too many unrecognised keys in config.json to list individually", logger_domain.Int("limit", maxReportedKeys))
		return
	}
	slices.Sort(unknown)
	l.Warn(ctx, "Ignoring unrecognised keys in config.json", logger_domain.Strings("keys", unknown))
}

// collectUnknownKeys records unknown struct fields in decoded JSON, ignoring case and
// allowing arbitrary map keys.
//
// Takes value (any) which is the decoded JSON value.
// Takes valueType (reflect.Type) which is the type it decodes into.
// Takes prefix (string) which is the path of value, ending in "." when not empty.
// Takes unknown (*[]string) which receives the paths of unknown keys.
func collectUnknownKeys(value any, valueType reflect.Type, prefix string, unknown *[]string) {
	switch valueType.Kind() {
	case reflect.Pointer:
		collectUnknownKeys(value, valueType.Elem(), prefix, unknown)
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return
		}
		fields := jsonFieldTypes(valueType)
		for key, child := range object {
			if len(*unknown) > maxReportedKeys {
				return
			}
			if len(key) > maxKeyBytes-len(prefix) {
				*unknown = append(*unknown, "<key longer than 512 bytes>")
				continue
			}
			fieldType, known := fields[strings.ToLower(key)]
			if !known {
				*unknown = append(*unknown, prefix+key)
				continue
			}
			collectUnknownKeys(child, fieldType, prefix+key+".", unknown)
		}
	case reflect.Slice, reflect.Array:
		items, ok := value.([]any)
		if !ok {
			return
		}
		itemPrefix := strings.TrimSuffix(prefix, ".")
		for index, item := range items {
			if len(*unknown) > maxReportedKeys {
				return
			}
			collectUnknownKeys(item, valueType.Elem(), itemPrefix+"["+strconv.Itoa(index)+"].", unknown)
		}
	default:
	}
}

// jsonFieldTypes maps the lower-cased JSON names of a struct's exported fields to their
// types.
//
// Takes structType (reflect.Type) which is the struct type.
//
// Returns map[string]reflect.Type which maps each JSON name to its field's type.
func jsonFieldTypes(structType reflect.Type) map[string]reflect.Type {
	fields := make(map[string]reflect.Type, structType.NumField())
	for field := range structType.Fields() {
		if !field.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		fields[strings.ToLower(name)] = field.Type
	}
	return fields
}

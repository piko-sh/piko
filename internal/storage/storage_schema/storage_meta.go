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

package storage_schema

import (
	"encoding/base64"
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/storage/storage_schema/storage_meta_pwk"
	"piko.sh/safeconv"
)

const (
	// maxTransformerChainNames bounds the names one transformer chain frame may hold.
	maxTransformerChainNames = 1024
)

var (
	// ErrEmptyMetadata is returned when there is no encoded metadata to decode.
	ErrEmptyMetadata = errors.New("storage metadata is empty")

	// ErrMetadataTooLarge is returned when encoded metadata exceeds its limit.
	ErrMetadataTooLarge = errors.New("storage metadata is larger than its limit")

	// metadataEncoding writes transformer chains into object metadata values, which
	// providers such as S3 store as text.
	metadataEncoding = base64.RawURLEncoding
)

// EncodeObjectMetadata encodes object metadata for a disk sidecar.
//
// Takes metadata (map[string]string) which holds the entries.
//
// Returns []byte which is the checksummed frame.
// Returns error when a string is not valid UTF-8 or the frame exceeds the reader's
// limits.
func EncodeObjectMetadata(metadata map[string]string) ([]byte, error) {
	record := storage_meta_pwk.ObjectMetadata{Entries: metadata}
	objectMetadataDefault.Ensure()
	encoded, err := storage_meta_pwk.EncodeObjectMetadata(nil, &record, wire.WithChecksum(true))
	if err != nil {
		return nil, fmt.Errorf("encoding object metadata: %w", err)
	}
	return encoded, nil
}

// DecodeObjectMetadata verifies and decodes a disk sidecar.
//
// Takes data ([]byte) which holds the frame.
//
// Returns map[string]string which owns its strings, or nil when there are no entries.
// Returns error which is ErrEmptyMetadata for empty input or wraps a verification error.
func DecodeObjectMetadata(data []byte) (map[string]string, error) {
	if len(data) == 0 {
		return nil, ErrEmptyMetadata
	}
	objectMetadataDefault.Ensure()
	view, err := storage_meta_pwk.OpenObjectMetadataLatest(data, nil)
	if err != nil {
		return nil, fmt.Errorf("opening object metadata: %w", err)
	}
	record := view.Decode()
	if len(record.Entries) == 0 {
		return nil, nil
	}
	return record.Entries, nil
}

// EncodeTransformerChain encodes transformer names as text for object metadata.
//
// Takes names ([]string) which lists the transformers in the order they ran.
//
// Returns string which holds the checksummed frame as unpadded base64url text.
// Returns error when a name is not valid UTF-8 or the chain exceeds its limit.
func EncodeTransformerChain(names []string) (string, error) {
	record := storage_meta_pwk.TransformerChain{Names: names}
	transformerChainDefault.Ensure()
	encoded, err := storage_meta_pwk.EncodeTransformerChain(nil, &record, wire.WithChecksum(true))
	if err != nil {
		return "", fmt.Errorf("encoding transformer chain: %w", err)
	}
	return metadataEncoding.EncodeToString(encoded), nil
}

// DecodeTransformerChain decodes transformer names from object metadata text.
//
// Takes text (string) which holds the frame as unpadded base64url text.
// Takes maxNames (int) which caps the name count and treats negative limits as zero.
//
// Returns []string which lists the transformers in the order they ran.
// Returns error which is ErrEmptyMetadata for empty text, wraps ErrMetadataTooLarge
// when the decoded size estimate or name count exceeds its limit, or reports a
// decoding or verification failure.
func DecodeTransformerChain(text string, maxNames int) ([]string, error) {
	if text == "" {
		return nil, ErrEmptyMetadata
	}
	if maxBytes := transformerChainDefault.Current().MaxBytes; safeconv.IntToUint64(metadataEncoding.DecodedLen(len(text))) > maxBytes {
		return nil, fmt.Errorf("%w: transformer chain of %d characters", ErrMetadataTooLarge, len(text))
	}
	data, err := metadataEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("decoding transformer chain text: %w", err)
	}
	transformerChainDefault.Ensure()
	view, err := storage_meta_pwk.OpenTransformerChainLatest(data, nil)
	if err != nil {
		return nil, fmt.Errorf("opening transformer chain: %w", err)
	}
	if count := view.NamesLen(); count > max(maxNames, 0) {
		return nil, fmt.Errorf("%w: %d transformer names, limit %d", ErrMetadataTooLarge, count, maxNames)
	}
	return view.Decode().Names, nil
}

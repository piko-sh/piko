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

package pdfwriter_adapters_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

type erroringReader struct {
	err error
}

func TestRegistryImageDataAdapter_RejectsOversizedImage(t *testing.T) {
	const oversize = (100 << 20) + 1

	mock := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{
				ActualVariants: []registry_dto.Variant{{VariantID: "source"}},
			}, nil
		},
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(repeatingReader(oversize)), nil
		},
	}

	adapter := pdfwriter_adapters.NewRegistryImageDataAdapter(mock)

	_, _, err := adapter.GetImageData(t.Context(), "/_piko/assets/huge.png")
	require.Error(t, err)
	assert.ErrorIs(t, err, pdfwriter_adapters.ErrImageDataTooLarge)
}

func TestRegistryImageDataAdapter_AllowsExactlyMaxSize(t *testing.T) {
	const exactSize = 100 << 20

	mock := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{
				ActualVariants: []registry_dto.Variant{{VariantID: "source"}},
			}, nil
		},
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			data := bytes.Repeat([]byte{0xFF}, exactSize)
			copy(data, []byte{0xFF, 0xD8, 0xFF, 0xE0})
			return io.NopCloser(bytes.NewReader(data)), nil
		},
	}

	adapter := pdfwriter_adapters.NewRegistryImageDataAdapter(mock)

	data, format, err := adapter.GetImageData(t.Context(), "/_piko/assets/borderline.jpg")
	require.NoError(t, err)
	assert.Equal(t, "jpeg", format)
	assert.Len(t, data, exactSize)
}

func TestRegistryImageDataAdapter_PropagatesArtefactNotFound(t *testing.T) {
	mock := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return nil, nil
		},
	}

	adapter := pdfwriter_adapters.NewRegistryImageDataAdapter(mock)
	_, _, err := adapter.GetImageData(t.Context(), "missing")
	require.Error(t, err)
	assert.NotErrorIs(t, err, pdfwriter_adapters.ErrImageDataTooLarge)
}

func TestRegistryImageDataAdapter_PropagatesReadError(t *testing.T) {
	wantErr := errors.New("network glitch")
	mock := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{
				ActualVariants: []registry_dto.Variant{{VariantID: "source"}},
			}, nil
		},
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(&erroringReader{err: wantErr}), nil
		},
	}

	adapter := pdfwriter_adapters.NewRegistryImageDataAdapter(mock)
	_, _, err := adapter.GetImageData(t.Context(), "broken")
	require.Error(t, err)
	assert.ErrorIs(t, err, wantErr)
}

func TestDataURIImageDataAdapter(t *testing.T) {
	t.Parallel()

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0}

	t.Run("decodes PNG and JPEG magic bytes", func(t *testing.T) {
		t.Parallel()

		adapter := pdfwriter_adapters.NewDataURIImageDataAdapter(nil)

		data, format, err := adapter.GetImageData(t.Context(), "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngBytes))
		require.NoError(t, err)
		assert.Equal(t, "png", format)
		assert.Equal(t, pngBytes, data)

		data, format, err = adapter.GetImageData(t.Context(), "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(jpegBytes))
		require.NoError(t, err)
		assert.Equal(t, "jpeg", format)
		assert.Equal(t, jpegBytes, data)
	})

	t.Run("falls back to header media type when magic bytes are unrecognised", func(t *testing.T) {
		t.Parallel()

		adapter := pdfwriter_adapters.NewDataURIImageDataAdapter(nil)
		raw := []byte("0123456789")
		encoded := base64.StdEncoding.EncodeToString(raw)

		data, format, err := adapter.GetImageData(t.Context(), "data:image/png;base64,"+encoded)
		require.NoError(t, err)
		assert.Equal(t, "png", format)
		assert.Equal(t, raw, data)

		data, format, err = adapter.GetImageData(t.Context(), "data:image/jpg;base64,"+encoded)
		require.NoError(t, err)
		assert.Equal(t, "jpeg", format)
		assert.Equal(t, raw, data)

		_, _, err = adapter.GetImageData(t.Context(), "data:image/gif;base64,"+encoded)
		require.Error(t, err)
	})

	t.Run("delegates non-data URI to fallback or returns error without fallback", func(t *testing.T) {
		t.Parallel()

		noFallback := pdfwriter_adapters.NewDataURIImageDataAdapter(nil)
		_, _, err := noFallback.GetImageData(t.Context(), "/assets/logo.png")
		require.Error(t, err)

		fallback := &pdfwriter_adapters.MockImageDataAdapter{
			GetImageDataFunc: func(_ context.Context, source string) ([]byte, string, error) {
				assert.Equal(t, "/assets/logo.png", source)
				return pngBytes, "png", nil
			},
		}
		withFallback := pdfwriter_adapters.NewDataURIImageDataAdapter(fallback)
		data, format, err := withFallback.GetImageData(t.Context(), "/assets/logo.png")
		require.NoError(t, err)
		assert.Equal(t, "png", format)
		assert.Equal(t, pngBytes, data)
	})

	t.Run("rejects malformed base64 and oversized payloads", func(t *testing.T) {
		t.Parallel()

		adapter := pdfwriter_adapters.NewDataURIImageDataAdapter(nil)

		_, _, err := adapter.GetImageData(t.Context(), "data:image/png;base64")
		require.Error(t, err)

		_, _, err = adapter.GetImageData(t.Context(), "data:image/png;base64,!!!not-base64!!!")
		require.Error(t, err)

		oversized := "data:image/png;base64," + strings.Repeat("A", (100<<20)*4/3+16)
		_, _, err = adapter.GetImageData(t.Context(), oversized)
		require.Error(t, err)
		assert.ErrorIs(t, err, pdfwriter_adapters.ErrImageDataTooLarge)
	})

	t.Run("default mock adapter returns error when callback is nil", func(t *testing.T) {
		t.Parallel()

		mock := &pdfwriter_adapters.MockImageDataAdapter{}
		_, _, err := mock.GetImageData(t.Context(), "logo.png")
		require.Error(t, err)
	})
}

func (e *erroringReader) Read(_ []byte) (int, error) {
	return 0, e.err
}

func repeatingReader(n int) io.Reader {
	header := []byte{0xFF, 0xD8, 0xFF, 0xE0}
	body := bytes.Repeat([]byte{0x00}, n-len(header))
	return io.MultiReader(bytes.NewReader(header), bytes.NewReader(body))
}

func TestRegistryImageDataAdapter_EmbedsTheServedSource(t *testing.T) {
	t.Parallel()

	pngHeader := []byte("\x89PNG\r\n\x1a\n")
	generatedAt := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	mock := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
				{VariantID: "source", StorageKey: "build/logo.png", Kind: registry_dto.KindSource, Status: registry_dto.VariantStatusReady,
					Producer: registry_dto.ProducerBuild, BuildRelease: "rel-1", CreatedAt: generatedAt},
				{VariantID: "source", StorageKey: "runtime/logo.png", Kind: registry_dto.KindSource, Status: registry_dto.VariantStatusReady,
					Producer: registry_dto.ProducerRuntime, CreatedAt: generatedAt.Add(time.Hour)},
			}}, nil
		},
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(append(append([]byte{}, pngHeader...), variant.StorageKey...))), nil
		},
	}

	data, format, err := pdfwriter_adapters.NewRegistryImageDataAdapter(mock).GetImageData(t.Context(), "/_piko/assets/logo.png")

	require.NoError(t, err)
	assert.Equal(t, "png", format)
	assert.Equal(t, "runtime/logo.png", string(bytes.TrimPrefix(data, pngHeader)))
}

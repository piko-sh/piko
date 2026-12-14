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

package templater_adapters

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/templater/templater_schema/page_metadata_pwk"
)

func samplePageMetadata() templater_dto.InternalMetadata {
	modified := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	return templater_dto.InternalMetadata{
		RenderError: nil,
		JSScriptMetas: []templater_dto.JSScriptMeta{
			{URL: "/_piko/js/page.js", PartialName: "nav", SRIHash: "sha384-abc"},
			{URL: "/_piko/js/b.js", PartialName: "", SRIHash: ""},
		},
		AssetRefs:        []pagecontract_dto.AssetRef{{Kind: "svg", Path: "icons/a.svg"}, {Kind: "svg", Path: "icons/b.svg"}},
		CustomTags:       []string{"piko-card", "piko-nav"},
		SupportedLocales: []string{"en", "fr", "de"},
		CachePolicy: templater_dto.CachePolicy{
			Key: "k", MaxAgeSeconds: 60, Enabled: true, OnRender: true, Static: true, MustRevalidate: true, NoStore: false,
		},
		Metadata: templater_dto.Metadata{
			LastModified: &modified, Language: "en", Title: "Hello world", RobotsRule: "noindex",
			ServerRedirect: "/a", ClientRedirect: "/b", StatusText: "OK", CacheKey: "ck", Keywords: "a,b,c",
			CanonicalURL: "https://example.com/hello", Description: "A page about things",
			OGTags:         []templater_dto.OGTag{{Property: "og:title", Content: "Hello"}, {Property: "og:type", Content: "website"}},
			AlternateLinks: []map[string]string{{"hreflang": "fr", "href": "https://example.com/fr/hello"}},
			MetaTags:       []templater_dto.MetaTag{{Name: "author", Content: "me"}},
			TwitterCards:   []templater_dto.MetaTag{{Name: "twitter:card", Content: "summary"}},
			StructuredData: []string{`{"@type":"WebPage"}`},
			RedirectStatus: 302,
			Status:         200,
		},
		UsesCaptcha: true,
	}
}

func TestPageMetadataCodec_RoundTrip(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		metadata templater_dto.InternalMetadata
	}{
		{name: "full metadata", metadata: samplePageMetadata()},
		{name: "empty metadata", metadata: templater_dto.InternalMetadata{}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			encoded, err := encodePageMetadata(&testCase.metadata)
			require.NoError(t, err)

			decoded, err := decodePageMetadata(encoded)
			require.NoError(t, err)
			assert.Equal(t, testCase.metadata, decoded)
		})
	}
}

func TestPageMetadataCodec_RejectsBadFrames(t *testing.T) {
	t.Parallel()

	for _, data := range [][]byte{nil, []byte("not a frame"), []byte(`{"title":"old JSON entry"}`)} {
		_, err := decodePageMetadata(data)
		require.Error(t, err, "%q", data)
	}
}

func TestConfigureFrameLimits_AppliesTheSizeLimit(t *testing.T) {
	t.Cleanup(pageMetadataDefault.Reset)

	metadata := samplePageMetadata()
	encoded, err := encodePageMetadata(&metadata)
	require.NoError(t, err)

	ConfigureFrameLimits(FrameLimits{MaxPageMetadataBytes: 64})
	assert.Equal(t, uint64(64), pageMetadataDefault.Limits().MaxBytes)
	_, err = encodePageMetadata(&metadata)
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "the encoder checks the same limits as the reader")
	_, err = decodePageMetadata(encoded)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	ConfigureFrameLimits(FrameLimits{})
	assert.Equal(t, uint64(DefaultMaxPageMetadataBytes), pageMetadataDefault.Limits().MaxBytes)
	assert.True(t, pageMetadataDefault.Limits().RequireFingerprint)
	assert.False(t, pageMetadataDefault.Limits().RequireChecksum)
}

func TestUnconfiguredPageMetadataEnforcesItsPreset(t *testing.T) {
	pageMetadataDefault.Reset()
	t.Cleanup(pageMetadataDefault.Reset)

	metadata := samplePageMetadata()
	record := toPageMetadataRecord(&metadata)
	salted, err := page_metadata_pwk.EncodePageMetadata(nil, &record,
		wire.WithEncodeLimits(wire.VerifyLimits{}), wire.WithFingerprintSalt([]byte("another build")))
	require.NoError(t, err)

	_, err = decodePageMetadata(salted)
	require.ErrorIs(t, err, wire.ErrSchemaMismatch, "an unconfigured package still requires the exact schema")
	assert.Equal(t, uint64(DefaultMaxPageMetadataBytes), pageMetadataDefault.Limits().MaxBytes)
}

func BenchmarkPageMetadataCodec_Decode(b *testing.B) {
	metadata := samplePageMetadata()
	encoded, err := encodePageMetadata(&metadata)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(encoded)))
	for b.Loop() {
		if _, err := decodePageMetadata(encoded); err != nil {
			b.Fatal(err)
		}
	}
}

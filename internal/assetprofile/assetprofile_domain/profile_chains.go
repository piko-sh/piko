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

package assetprofile_domain

import (
	"strings"

	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/registry/registry_dto"
)

// buildMinifyCompressChain creates a chain of profiles for minifying and then compressing
// an asset with gzip and brotli.
//
// Takes minifyCapability (string) which specifies the capability needed to minify the
// asset.
// Takes dependsOn (string) which specifies the input profile this chain depends on.
// Takes minifiedType (string) which specifies the asset type after minifying.
// Takes mimeType (string) which specifies the MIME type for the asset.
// Takes minExt (string) which specifies the file extension for minified files.
//
// Returns []registry_dto.NamedProfile which contains the minify and compress profiles for
// the chain.
func buildMinifyCompressChain(
	minifyCapability, dependsOn, minifiedType, mimeType, minExt string,
) []registry_dto.NamedProfile {
	compressedType := "compressed-" + strings.TrimPrefix(minifiedType, "minified-")
	return buildMinifyCompressChainWithPriority(
		minifyCapability, dependsOn, minifiedType, mimeType, minExt,
		registry_dto.PriorityWant, compressedType,
	)
}

// buildMinifyCompressChainWithPriority creates a minify -> compress chain with custom
// priority.
//
// Takes minifyCapability (string) which specifies the capability for minifying.
// Takes dependsOn (string) which specifies the profile this chain depends on.
// Takes minifiedType (string) which specifies the type for minified output.
// Takes mimeType (string) which specifies the MIME type for the output.
// Takes minExt (string) which specifies the file extension for minified files.
// Takes minifyPriority (registry_dto.ProfilePriority) which sets the priority for the
// minify profile.
// Takes compressedType (string) which specifies the type for compressed output.
//
// Returns []registry_dto.NamedProfile which contains the minify profile followed by gzip
// and brotli compression profiles.
func buildMinifyCompressChainWithPriority(
	minifyCapability, dependsOn, minifiedType, mimeType, minExt string,
	minifyPriority registry_dto.ProfilePriority,
	compressedType string,
) []registry_dto.NamedProfile {
	return []registry_dto.NamedProfile{
		MakeProfile(profileMinified, minifyPriority, minifyCapability, dependsOn,
			map[string]string{
				tagKeyType:             minifiedType,
				tagKeyStorageBackendID: blobStoreID,
				tagKeyMIMEType:         mimeType,
				tagKeyFileExtension:    minExt,
			},
			nil,
		),
		MakeProfile(profileGzip, registry_dto.PriorityWant, capabilities_dto.CapabilityCompressGzip.String(), profileMinified,
			map[string]string{
				tagKeyType:             compressedType,
				tagKeyContentEncoding:  "gzip",
				tagKeyStorageBackendID: blobStoreID,
				tagKeyMIMEType:         mimeType,
				tagKeyFileExtension:    minExt + ".gz",
			},
			nil,
		),
		MakeProfile(profileBrotli, registry_dto.PriorityWant, capabilities_dto.CapabilityCompressBrotli.String(), profileMinified,
			map[string]string{
				tagKeyType:             compressedType,
				tagKeyContentEncoding:  "br",
				tagKeyStorageBackendID: blobStoreID,
				tagKeyMIMEType:         mimeType,
				tagKeyFileExtension:    minExt + ".br",
			},
			nil,
		),
	}
}

// buildCompressChain creates a gzip and brotli profile chain from a source profile.
//
// Takes dependsOn (string) which specifies the source profile this chain depends on.
// Takes assetType (string) which identifies the type of asset being compressed.
// Takes mimeType (string) which specifies the content type of the asset.
// Takes ext (string) which provides the base file extension for compressed outputs.
//
// Returns []registry_dto.NamedProfile which contains the gzip and brotli compression
// profiles.
func buildCompressChain(dependsOn, assetType, mimeType, ext string) []registry_dto.NamedProfile {
	return []registry_dto.NamedProfile{
		MakeProfile(profileGzip, registry_dto.PriorityWant, capabilities_dto.CapabilityCompressGzip.String(), dependsOn,
			map[string]string{
				tagKeyType:             assetType,
				tagKeyContentEncoding:  "gzip",
				tagKeyStorageBackendID: blobStoreID,
				tagKeyMIMEType:         mimeType,
				tagKeyFileExtension:    ext + ".gz",
			},
			nil,
		),
		MakeProfile(profileBrotli, registry_dto.PriorityWant, capabilities_dto.CapabilityCompressBrotli.String(), dependsOn,
			map[string]string{
				tagKeyType:             assetType,
				tagKeyContentEncoding:  "br",
				tagKeyStorageBackendID: blobStoreID,
				tagKeyMIMEType:         mimeType,
				tagKeyFileExtension:    ext + ".br",
			},
			nil,
		),
	}
}

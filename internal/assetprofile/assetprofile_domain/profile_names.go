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

const (
	// profileMinified is the profile name for minified output variants.
	profileMinified = "minified"

	// profileGzip is the profile name for gzip compression.
	profileGzip = "gzip"

	// profileBrotli is the profile name for Brotli compression.
	profileBrotli = "br"

	// profileSource is the base profile name for unprocessed source files.
	profileSource = "source"

	// profileCompiledJS is the profile name for compiled JavaScript components.
	profileCompiledJS = "compiled_js"

	// profileTranspiledJS is the profile name for TypeScript-to-JavaScript transpilation
	// output.
	profileTranspiledJS = "transpiled_js"

	// blobStoreID is the storage backend identifier for cached assets.
	blobStoreID = "local_disk_cache"

	// mimeTypeJS is the MIME type for JavaScript files.
	mimeTypeJS = "application/javascript"

	// fileExtensionJS is the file extension for JavaScript files.
	fileExtensionJS = ".js"

	// tagKeyType is the profile tag key naming the artefact type.
	tagKeyType = "type"

	// tagKeyStorageBackendID is the profile tag key naming the storage backend.
	tagKeyStorageBackendID = "storageBackendId"

	// tagKeyMIMEType is the profile tag key holding the output MIME type.
	tagKeyMIMEType = "mimeType"

	// tagKeyFileExtension is the profile tag key holding the output file extension.
	tagKeyFileExtension = "fileExtension"

	// tagKeyContentEncoding is the profile tag key holding the output content encoding.
	tagKeyContentEncoding = "contentEncoding"

	// mimeTypeCSS is the MIME type for CSS stylesheets.
	mimeTypeCSS = "text/css"

	// mimeTypeSVG is the MIME type for SVG images.
	mimeTypeSVG = "image/svg+xml"

	// mimeTypeIcon is the MIME type for icon files.
	mimeTypeIcon = "image/x-icon"

	// mimeTypePNG is the MIME type for PNG image files.
	mimeTypePNG = "image/png"

	// mimeTypeWebmanifest is the MIME type for web app manifest files.
	mimeTypeWebmanifest = "application/manifest+json"

	// extensionMinJS is the file extension for pre-minified JavaScript files.
	extensionMinJS = ".min.js"

	// minifiedTypeJS is the asset type tag for minified JavaScript output.
	minifiedTypeJS = "minified-js"

	// profileSliceCapacity sets the initial capacity of a build profile slice.
	profileSliceCapacity = 4
)

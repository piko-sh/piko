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

package sourceset_dto

// SourceKind is the kind of entry point a source file becomes.
type SourceKind uint8

const (
	// KindUnknown is a file outside every entry-point directory.
	KindUnknown SourceKind = iota

	// KindPage is a file in the pages directory, routable unless it is an error page.
	KindPage

	// KindPartial is a file in the partials directory.
	KindPartial

	// KindEmail is a file in the emails directory.
	KindEmail

	// KindPdf is a file in the PDFs directory.
	KindPdf

	// KindE2EPage is a test page in the end-to-end pages directory.
	KindE2EPage

	// KindE2EPartial is a test partial in the end-to-end partials directory.
	KindE2EPartial
)

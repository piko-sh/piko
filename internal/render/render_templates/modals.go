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

package render_templates

// EmailPageData holds data for rendering email page templates.
type EmailPageData struct {
	// Title is the page title shown in the email header.
	Title string

	// Styling contains the CSS styling rules for the email.
	Styling string

	// BaseStyling contains base CSS styles for the email.
	BaseStyling string

	// RenderedContent is the email body after template rendering.
	RenderedContent string

	// BackgroundColor is the CSS background colour for the email.
	BackgroundColor string

	// BodyInlineStyles contains CSS styles to be applied inline to the email body.
	BodyInlineStyles string

	// Lang is the language code for the email content.
	Lang string

	// Dir is the text direction for the email content. Valid values are ltr or rtl.
	Dir string

	// PreservedHeadBlocks contains raw HTML blocks to preserve in the email head element.
	PreservedHeadBlocks []string
}

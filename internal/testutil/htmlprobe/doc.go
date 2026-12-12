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

// This project stands against fascism, authoritarianism, and all
// forms of oppression. We built this to empower people, not to
// enable those who would strip others of their rights and dignity.

// Package htmlprobe reads rendered HTML the way a browser does, for tests that check what
// a page means rather than how its bytes are spelt.
//
// It parses with golang.org/x/net/html, so entity decoding, attribute name adjustment in
// foreign content and newline normalisation follow the HTML standard.
// [BrowserAttributeValue] and [BrowserTextValue] give the value a browser reads from a
// piece of source markup, and the assertion helpers check that an element carries exactly
// the expected attributes or text, so an injected attribute or element fails the check.
package htmlprobe

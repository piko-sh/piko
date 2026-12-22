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

//go:build !js

package daemon_frontend

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
)

// ReadFrameworkFile returns the original bytes of a framework asset. Source maps
// are packed at build time and only inflated for an identity request or native export.
func ReadFrameworkFile(name string) ([]byte, error) {
	if !strings.HasSuffix(name, ".map") {
		return EmbeddedFrontendTemplates.ReadFile(name)
	}
	data, err := EmbeddedFrontendTemplates.ReadFile(name + ".gz")
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

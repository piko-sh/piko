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

package quickpackages

import (
	"bytes"
	"io"
)

// exactExportReader wraps export data for gcexportdata.Read so it copies the data into
// one buffer of exactly its length, instead of reading it through io.ReadAll, which still
// allocates and copies intermediate buffers before it returns the final slice.
//
// Takes data ([]byte) which is the export data.
//
// Returns *io.LimitedReader which reads exactly data.
func exactExportReader(data []byte) *io.LimitedReader {
	return &io.LimitedReader{R: bytes.NewReader(data), N: int64(len(data))}
}

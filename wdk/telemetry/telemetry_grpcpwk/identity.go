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

package telemetry_grpcpwk

import (
	"strings"
	"unicode/utf8"
)

const (
	// maxHostnameLen limits the hostname length in bytes.
	maxHostnameLen = 253

	// maxInstanceIDLen limits the instance identifier length in bytes.
	maxInstanceIDLen = 128

	// maxServiceNameLen limits the service name length in bytes.
	maxServiceNameLen = 128

	// maxServiceVersionLen limits the service version length in bytes.
	maxServiceVersionLen = 64

	// maxEnvironmentLen limits the deployment environment length in bytes.
	maxEnvironmentLen = 64

	// maxRegionLen limits the region length in bytes.
	maxRegionLen = 64

	// utf8ReplacementCharacter replaces each run of invalid UTF-8 bytes.
	utf8ReplacementCharacter = "�"
)

// clipIdentity caps identity strings before sending and after receiving a batch.
func (bt *Batch) clipIdentity() {
	bt.InstanceID = clip(bt.InstanceID, maxInstanceIDLen)
	bt.Hostname = clip(bt.Hostname, maxHostnameLen)
	bt.ServiceName = clip(bt.ServiceName, maxServiceNameLen)
	bt.ServiceVersion = clip(bt.ServiceVersion, maxServiceVersionLen)
	bt.Environment = clip(bt.Environment, maxEnvironmentLen)
	bt.Region = clip(bt.Region, maxRegionLen)
}

// normaliseIdentity clips identity strings and resets negative start times and process
// IDs to zero to mark them as unknown.
func (bt *Batch) normaliseIdentity() {
	bt.clipIdentity()
	bt.StartedAtMilliseconds = max(bt.StartedAtMilliseconds, 0)
	bt.PID = max(bt.PID, 0)
}

// clip shortens an identity field at a UTF-8 boundary and counts each truncation.
//
// Invalid UTF-8 is replaced with U+FFFD first, as the encoder would, so the replacement
// cannot push the field past its cap after clipping.
//
// Takes value (string) which supplies the original field.
// Takes maxBytes (int) which limits the field length in bytes. Negative limits count as
// zero.
//
// Returns string which holds the field within the byte limit.
func clip(value string, maxBytes int) string {
	if !utf8.ValidString(value) {
		value = strings.ToValidUTF8(value, utf8ReplacementCharacter)
	}
	clipped, truncated := TruncateUTF8(value, maxBytes)
	if truncated {
		identityTruncationCount.Add(1)
	}

	return clipped
}

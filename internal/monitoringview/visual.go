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

package monitoringview

import (
	"net/netip"
	"net/url"
	"os"
	"strings"
)

const (
	// visualSessionEnvironmentVariable names the environment variable that holds the
	// local inspector session link.
	visualSessionEnvironmentVariable = "PIKO_VISUAL_SESSION_URL"

	// maxVisualSessionLinkLength is the longest session link accepted.
	maxVisualSessionLinkLength = 4096
)

// VisualSessionLink returns the local inspector session link that the user set in the
// PIKO_VISUAL_SESSION_URL environment variable. It never picks a running application by
// itself.
//
// Returns string which is the checked link, or empty when none is set or the link is
// not allowed (see ValidateVisualSessionLink).
func VisualSessionLink() string {
	return ValidateVisualSessionLink(os.Getenv(visualSessionEnvironmentVariable))
}

// ValidateVisualSessionLink checks that a session link points at this machine over plain
// HTTP, so a link cannot send session data to another host.
//
// The link must use the http scheme, name localhost or a loopback address, and carry no
// user information or query string. A fragment is kept, because the inspector reads its
// session token from there.
//
// Takes raw (string) which is the link to check.
//
// Returns string which is the normalised link, or empty when the link is not allowed.
func ValidateVisualSessionLink(raw string) string {
	if raw == "" || len(raw) > maxVisualSessionLinkLength {
		return ""
	}
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "http" || link.User != nil || link.RawQuery != "" || link.ForceQuery || link.Opaque != "" {
		return ""
	}
	if !isLoopbackHostName(link.Hostname()) {
		return ""
	}
	return link.String()
}

// isLoopbackHostName reports whether a host name is localhost or a loopback address.
//
// Takes host (string) which is the host without a port.
//
// Returns bool which is true for this machine.
func isLoopbackHostName(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.Unmap().IsLoopback()
}

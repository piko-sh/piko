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

package annotator_domain

import (
	"errors"
	"fmt"
)

var (
	// ErrIntrospectionStale reports a change that requires type introspection to run again.
	ErrIntrospectionStale = errors.New("cached introspection is stale for this edit")
)

// admitRefresh rejects edits that change a template input to cached type introspection.
//
// Takes sourcePath (string) which names the edited component.
// Takes before (string) which is the introspection digest the snapshot was introspected
// with.
// Takes after (string) which is the introspection digest of the edited component.
//
// Returns error when the digests differ, wrapping ErrIntrospectionStale.
func admitRefresh(sourcePath, before, after string) error {
	if before == after {
		return nil
	}
	return fmt.Errorf("%w: %s changed an input of type introspection", ErrIntrospectionStale, sourcePath)
}

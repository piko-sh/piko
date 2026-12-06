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

package coordinator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestChangeSet_TrustedNeedsAKnownBaseNotAfterItsHead(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		changeSet *ChangeSet
		name      string
		trusted   bool
	}{
		{name: "nil", changeSet: nil, trusted: false},
		{name: "unknown base", changeSet: &ChangeSet{Base: 0, Head: 4}, trusted: false},
		{name: "head before base", changeSet: &ChangeSet{Base: 5, Head: 4}, trusted: false},
		{name: "no change since base", changeSet: &ChangeSet{Base: 4, Head: 4}, trusted: true},
		{name: "changes since base", changeSet: &ChangeSet{Paths: []string{"/p/a.pk"}, Base: 4, Head: 6}, trusted: true},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.trusted, testCase.changeSet.Trusted(), testCase.name)
	}
}

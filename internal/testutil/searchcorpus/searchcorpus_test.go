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

package searchcorpus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarkdown_LoadsEveryPageInNameOrder(t *testing.T) {
	t.Parallel()

	items := Markdown(t)

	require.Len(t, items, 8)
	assert.Equal(t, "/docs/assets", items[0].URL)
	assert.Equal(t, "assets", items[0].Metadata["title"])
	for _, item := range items {
		assert.Contains(t, item.RawContent, "component")
	}
}

func TestGenerated_IsDeterministic(t *testing.T) {
	t.Parallel()

	first := Generated(3, 5)
	second := Generated(3, 5)

	require.Len(t, first, 3)
	assert.Equal(t, first, second)
	assert.Equal(t, "/docs/page-2", first[2].URL)
	assert.Equal(t, "search collection server cache layout ", first[0].RawContent)
}

func TestGenerated_NegativeCountGivesEmptyCorpus(t *testing.T) {
	t.Parallel()

	assert.Empty(t, Generated(-1, 5))
}

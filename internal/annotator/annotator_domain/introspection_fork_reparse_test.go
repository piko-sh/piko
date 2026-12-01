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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReparseMutableComponentData_ReusesTheCachedScriptAnalysis(t *testing.T) {
	t.Parallel()

	const validScript = "<script type=\"application/x-go\">\npackage main\n\nfunc Render() {}\n</script>\n"
	cached, _, err := ParsePK(t.Context(), []byte("<template><p>one</p></template>\n"+validScript), "/project/pages/a.pk")
	require.NoError(t, err)

	brokenScript := "<script type=\"application/x-go\">\npackage main\n\nfunc Render( {\n</script>\n"
	refreshed, err := reparseMutableComponentData(t.Context(), cached, []byte("<template><p>two</p></template>\n"+brokenScript))

	require.NoError(t, err, "the fast path runs only while the script is unchanged, so it is not analysed again")
	assert.Same(t, cached.Script, refreshed.Script)
}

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

package interpreted_test

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/testutil"
)

const (
	loopFixtureSource  = "testdata/33_hoisted_loop_and_branch_bodies/src"
	maximumFuzzedLoops = 4
	maximumFuzzedItems = 4
	maximumFuzzedDepth = 3
)

var (
	fuzzedLoopTags       = []string{"div", "span", "b", "i", "em", "section"}
	fuzzedLoopTexts      = []string{"row", "a &amp; b", "1 &lt; 2", "say \"hi\"", "it's", "{{ state.Label }}"}
	fuzzedLoopAttributes = []string{`class="row"`, `title="a &amp; b"`, `data-x="1"`, `id="fixed"`, `p-key="'k'"`}
	fuzzedLoopConditions = []string{"", `p-if="state.Open"`, `p-if="item != ''"`, `p-if="!state.Open"`}
)

func FuzzInterpretedRunner_HoistedLoopBodiesRenderLikeFreshNodes(f *testing.F) {
	if testing.Short() {
		f.Skip("skipping the hoisted loop lane in short mode")
	}
	for _, seed := range []uint64{1, 2, 3, 4} {
		f.Add(seed, uint8(seed))
	}

	f.Fuzz(func(t *testing.T, seed uint64, items uint8) {
		page := fuzzedLoopPage(rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)), int(items)%maximumFuzzedItems+1)

		fresh := renderFuzzedPage(t, page, false)
		hoisted := renderFuzzedPage(t, page, true)

		assert.Equal(t, string(fresh), string(hoisted), "a loop over a static body renders differently when the body is hoisted:\n%s", page)
	})
}

func fuzzedLoopPage(random *rand.Rand, items int) string {
	var template strings.Builder
	template.WriteString("<template>\n  <main>\n")
	for range random.IntN(maximumFuzzedLoops) + 1 {
		tag := fuzzedLoopTags[random.IntN(len(fuzzedLoopTags))]
		_, _ = fmt.Fprintf(&template, "    <%s p-for=\"item in state.Items\" %s %s>%s</%s>\n",
			tag,
			fuzzedLoopAttributes[random.IntN(len(fuzzedLoopAttributes))],
			fuzzedLoopConditions[random.IntN(len(fuzzedLoopConditions))],
			fuzzedStaticBody(random, 0),
			tag)
	}
	template.WriteString("  </main>\n</template>\n")
	quoted := make([]string, items)
	for index := range quoted {
		quoted[index] = fmt.Sprintf("%q", fmt.Sprintf("item %d", index))
	}
	_, _ = fmt.Fprintf(&template, `
<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
	Label string
	Items []string
	Open  bool
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: "label & more", Items: []string{%s}, Open: true}, piko.Metadata{}, nil
}
</script>
`, strings.Join(quoted, ", "))
	return template.String()
}

func fuzzedStaticBody(random *rand.Rand, depth int) string {
	var body strings.Builder
	for range random.IntN(3) + 1 {
		if depth >= maximumFuzzedDepth || random.IntN(2) == 0 {
			body.WriteString(fuzzedLoopTexts[random.IntN(len(fuzzedLoopTexts))])
			continue
		}
		tag := fuzzedLoopTags[random.IntN(len(fuzzedLoopTags))]
		attribute := ""
		if random.IntN(2) == 0 {
			attribute = " " + fuzzedLoopAttributes[random.IntN(len(fuzzedLoopAttributes)-1)]
		}
		_, _ = fmt.Fprintf(&body, "<%s%s>%s</%s>", tag, attribute, fuzzedStaticBody(random, depth+1), tag)
	}
	return body.String()
}

func renderFuzzedPage(t *testing.T, page string, hoisting bool) []byte {
	t.Helper()
	resetGlobalStateForTestIsolation()
	tc := stageFuzzedFixture(t, page)
	spec := loadTestSpec(t, tc)
	server, _, cleanup := setupServer(t, tc, spec,
		bootstrap.WithStaticHoisting(hoisting),
		piko.WithExperimentalPrerendering(false),
	)
	defer cleanup()
	defer server.Close()

	require.NoError(t, server.Generate(context.Background(), piko.RunModeDevInterpreted), "the fuzzed page must build:\n%s", page)
	response := serveWithin(t, server.GetHandler(), spec.RequestURL, requestTimeout)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusOK, response.StatusCode, "the fuzzed page must render:\n%s", page)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return normaliseHTML(body)
}

func stageFuzzedFixture(t *testing.T, page string) testCase {
	t.Helper()
	return stageFuzzedProject(t, map[string]string{"pages/main.pk": page})
}

func stageFuzzedProject(t *testing.T, files map[string]string) testCase {
	t.Helper()
	pikoRoot, err := filepath.Abs(filepath.Join(loopFixtureSource, "..", "..", "..", "..", "..", ".."))
	require.NoError(t, err)
	root := t.TempDir()
	source := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(source, 0o755))

	goMod, err := os.ReadFile(filepath.Join(loopFixtureSource, "go.mod"))
	require.NoError(t, err)
	goMod = []byte(testutil.PinLocalReplaces(string(goMod), pikoRoot))
	require.NoError(t, os.WriteFile(filepath.Join(source, "go.mod"), goMod, 0o600))
	for _, name := range []string{"go.sum", "go.work", "piko_dependency.go"} {
		content, readErr := os.ReadFile(filepath.Join(loopFixtureSource, name))
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(source, name), content, 0o600))
	}
	for name, content := range files {
		path := filepath.Join(source, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "testspec.json"), []byte(`{"requestURL": "/main", "expectedStatus": 200}`), 0o600))
	return testCase{Name: "fuzzed project", Path: root}
}

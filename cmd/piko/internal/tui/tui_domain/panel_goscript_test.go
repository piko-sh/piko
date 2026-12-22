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

package tui_domain

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeGoScriptInspector struct {
	components []GoScriptComponent
}

func (*fakeGoScriptInspector) Name() string                 { return "fake-goscript" }
func (*fakeGoScriptInspector) Health(context.Context) error { return nil }
func (*fakeGoScriptInspector) Close() error                 { return nil }
func (f *fakeGoScriptInspector) ListComponents(context.Context) ([]GoScriptComponent, error) {
	return f.components, nil
}

// TestGoScriptPanelShowsTheCatalogue: the panel shows what the dev widget's GoScript tab
// does for each script: tag, kind, target, generation, package, diagnostics and explain
// remarks (W22.31).
func TestGoScriptPanelShowsTheCatalogue(t *testing.T) {
	provider := &fakeGoScriptInspector{components: []GoScriptComponent{
		{Source: "components/pp-counter.pkc", Tag: "pp-counter", Kind: "component", Generation: "generation-0123456789abcdef0123",
			Target: "wasm-browser", UsesWasm: true, Package: "piko/components/pp_counter", Explain: []string{"inline Add: applied"},
			Updated: time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)},
		{Source: "pages/index.pk", Kind: "page", Target: "js", Diagnostics: []string{"index.pk:3:2: undefined: x"}},
	}}
	p := NewGoScriptPanel(provider, nil)
	msg := p.Init()()
	_, _ = p.Update(msg)
	view := p.DetailView(120, 60)
	for _, want := range []string{"PP-COUNTER [COMPONENT]", "wasm-browser (WebAssembly)", "generation-01234", "piko/components/pp_counter",
		"inline Add: applied", "PAGES/INDEX.PK [PAGE]", "failed", "undefined: x", "2 scripts, 1 failed"} {
		require.True(t, strings.Contains(view, want), "missing %q in:\n%s", want, view)
	}
	require.NotEmpty(t, p.View(100, 40))
}

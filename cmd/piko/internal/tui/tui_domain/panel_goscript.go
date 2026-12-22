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
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"piko.sh/piko/cmd/piko/internal/inspector"
	"piko.sh/piko/wdk/clock"
)

const (
	// goscriptRefreshTimeout caps the ListGoScriptComponents fetch.
	goscriptRefreshTimeout = 5 * time.Second

	// goscriptTitle is the panel title.
	goscriptTitle = "GoScript"

	// goscriptGenerationChars is how much of a generation the panel shows, as the dev
	// widget does.
	goscriptGenerationChars = 16
)

// goscriptRefreshMessage carries the result of a fetch.
type goscriptRefreshMessage struct {
	// err is the fetch error, or nil on success.
	err error

	// components are the fetched scripts.
	components []GoScriptComponent
}

// GoScriptPanel lists the app's lang="gs" scripts with what the dev widget's GoScript tab
// shows (/_piko/dev/gs): each script's tag or source, kind, target, generation, package,
// native module, the diagnostics of its last compile and goscript's explain remarks.
// Implements Panel.
type GoScriptPanel struct {
	// clock supplies time for tests; defaults to the real clock.
	clock clock.Clock

	// provider supplies the scripts.
	provider GoScriptInspector

	// err holds the last refresh error, or nil after success.
	err error

	// components holds the last fetched scripts; nil before the first answer.
	components []GoScriptComponent

	BasePanel

	// stateMutex guards err and components.
	stateMutex sync.RWMutex
}

var _ Panel = (*GoScriptPanel)(nil)

// NewGoScriptPanel constructs a GoScriptPanel.
//
// Takes provider (GoScriptInspector) which supplies the scripts.
// Takes c (clock.Clock) which yields the current time; nil falls back to the real clock.
//
// Returns *GoScriptPanel ready to register with the model.
func NewGoScriptPanel(provider GoScriptInspector, c clock.Clock) *GoScriptPanel {
	if c == nil {
		c = clock.RealClock()
	}
	p := &GoScriptPanel{
		BasePanel:  NewBasePanel("goscript", goscriptTitle),
		clock:      c,
		provider:   provider,
		stateMutex: sync.RWMutex{},
		err:        nil,
		components: nil,
	}
	p.SetKeyMap([]KeyBinding{{Key: "r", Description: "Refresh"}})
	return p
}

// Init triggers an initial refresh.
//
// Returns tea.Cmd which is the initial refresh command.
func (p *GoScriptPanel) Init() tea.Cmd { return p.refresh() }

// Update handles messages.
//
// Takes message (tea.Msg) which is the message to process.
//
// Returns Panel which is the receiver.
// Returns tea.Cmd which is the resulting command.
func (p *GoScriptPanel) Update(message tea.Msg) (Panel, tea.Cmd) {
	switch msg := message.(type) {
	case tea.KeyPressMsg:
		if msg.String() == "r" {
			return p, p.refresh()
		}
	case goscriptRefreshMessage:
		p.stateMutex.Lock()
		p.err = msg.err
		if msg.err == nil {
			p.components = msg.components
		}
		p.stateMutex.Unlock()
		return p, nil
	case DataUpdatedMessage, TickMessage:
		return p, p.refresh()
	}
	return p, nil
}

// View renders the panel, or a hint when the server exposes no GoScript inspector.
//
// Takes width (int) which is the allocated panel width.
// Takes height (int) which is the allocated panel height.
//
// Returns string which is the framed panel body.
func (p *GoScriptPanel) View(width, height int) string {
	p.SetSize(width, height)
	components, err := p.snapshot()
	if IsServiceUnavailable(err) {
		return p.RenderFrame(RenderDimText(ServiceUnavailableHint(goscriptTitle,
			"GoScript components are unavailable. The server has no GoScript product store, or predates the inspector.")))
	}
	if err != nil {
		var b strings.Builder
		RenderErrorState(&b, err)
		return p.RenderFrame(strings.TrimSuffix(b.String(), stringNewline))
	}
	if components == nil {
		return p.RenderFrame(RenderDimText("Fetching GoScript components..."))
	}
	body := GoScriptDetailBody(components)
	return p.RenderFrame(RenderDetailBody(nil, body.WithoutHeader(), p.ContentWidth(), p.ContentHeight()))
}

// DetailView renders the right-pane detail.
//
// Takes width (int) which is the detail pane width.
// Takes height (int) which is the detail pane height.
//
// Returns string which is the rendered detail body.
func (p *GoScriptPanel) DetailView(width, height int) string {
	components, err := p.snapshot()
	if err != nil {
		return RenderDetailBody(nil, inspector.DetailBody{Title: goscriptTitle, Subtitle: "", Sections: []inspector.DetailSection{
			inspector.NewDetailSection("Error", []inspector.DetailRow{inspector.NewDetailRow("Reason", err.Error())}),
		}}, width, height)
	}
	return RenderDetailBody(nil, GoScriptDetailBody(components), width, height)
}

// snapshot reads the cached state under the lock.
//
// Returns []GoScriptComponent which is the last list.
// Returns error which is the last refresh error.
func (p *GoScriptPanel) snapshot() ([]GoScriptComponent, error) {
	p.stateMutex.RLock()
	defer p.stateMutex.RUnlock()
	return p.components, p.err
}

// GoScriptDetailBody builds the detail body: one section per script, in the dev widget's
// words and order.
//
// Takes components ([]GoScriptComponent) which are the scripts.
//
// Returns inspector.DetailBody describing them.
func GoScriptDetailBody(components []GoScriptComponent) inspector.DetailBody {
	failed := 0
	sections := make([]inspector.DetailSection, 0, len(components))
	for i := range components {
		c := &components[i]
		name := c.Tag
		if name == "" {
			name = c.Source
		}
		target := c.Target
		if target == "" {
			target = "-"
		}
		if c.UsesWasm {
			target += " (WebAssembly)"
		}
		generation := c.Generation
		if generation == "" {
			generation = "failed"
			failed++
		} else if len(generation) > goscriptGenerationChars {
			generation = generation[:goscriptGenerationChars]
		}
		pkg := c.Package
		if pkg == "" {
			pkg = "-"
		}
		rows := []inspector.DetailRow{
			inspector.NewDetailRow("Source", c.Source),
			inspector.NewDetailRow("Target", target),
			inspector.NewDetailRow("Generation", generation),
			inspector.NewDetailRow("Package", pkg),
		}
		if c.NativeModule != "" {
			rows = append(rows, inspector.NewDetailRow("Native", c.NativeModule))
		}
		if !c.Updated.IsZero() {
			rows = append(rows, inspector.NewDetailRow("Compiled", c.Updated.Format(time.RFC3339)))
		}
		for _, d := range c.Diagnostics {
			rows = append(rows, inspector.NewDetailRow("!", d))
		}
		for _, remark := range c.Explain {
			rows = append(rows, inspector.NewDetailRow("Explain", remark))
		}
		sections = append(sections, inspector.NewDetailSection(fmt.Sprintf("%s [%s]", name, c.Kind), rows))
	}
	subtitle := fmt.Sprintf("%d scripts", len(components))
	if failed > 0 {
		subtitle += fmt.Sprintf(", %d failed", failed)
	}
	if len(components) == 0 {
		sections = append(sections, inspector.NewDetailSection("Scripts", []inspector.DetailRow{
			inspector.NewDetailRow("None", `no lang="gs" script has been compiled`),
		}))
	}
	return inspector.DetailBody{Title: goscriptTitle, Subtitle: subtitle, Sections: sections}
}

// refresh returns a Cmd that fetches the scripts.
//
// Returns tea.Cmd which delivers a goscriptRefreshMessage.
func (p *GoScriptPanel) refresh() tea.Cmd {
	return func() tea.Msg {
		if p.provider == nil {
			return goscriptRefreshMessage{err: errNoGoScriptInspector, components: nil}
		}
		ctx, cancel := context.WithTimeoutCause(context.Background(), goscriptRefreshTimeout,
			errors.New("goscript component list exceeded timeout"))
		defer cancel()
		components, err := p.provider.ListComponents(ctx)
		return goscriptRefreshMessage{components: components, err: err}
	}
}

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

package lsp_domain

import (
	"cmp"
	"context"
	"sync"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// phaseEarly marks diagnostics published as soon as the triggering document's own
	// component is annotated, before the analysis is assembled.
	phaseEarly publishPhase = iota

	// phaseFull marks diagnostics published from a committed analysis, a failure, a refresh
	// of the committed analysis, or a document's close.
	phaseFull
)

// publishPhase orders early diagnostics before full diagnostics for a generation.
type publishPhase uint8

// publishStamp orders diagnostics for one document.
type publishStamp struct {
	// generation is the workspace edit generation the analysis served.
	generation uint64

	// token orders analyses of the same generation and phase.
	token uint64

	// phase orders the early publish of an analysis before its full publish.
	phase publishPhase
}

// before compares stamps by generation, phase and token in that order.
//
// Takes other (publishStamp) which is the stamp to compare against.
//
// Returns bool which is true when the stamp is older than other.
func (s publishStamp) before(other publishStamp) bool {
	return cmp.Or(
		cmp.Compare(s.generation, other.generation),
		cmp.Compare(s.phase, other.phase),
		cmp.Compare(s.token, other.token),
	) < 0
}

// diagnosticsRenderer produces the diagnostics for a pending publish outside the
// publisher lock.
//
// Returns []protocol.Diagnostic which contains the diagnostics to send to the client.
type diagnosticsRenderer func(ctx context.Context) []protocol.Diagnostic

// pendingDiagnostics holds the renderer and version for an accepted notification.
type pendingDiagnostics struct {
	// render produces the diagnostics.
	render diagnosticsRenderer

	// stamp identifies the publish.
	stamp publishStamp

	// version identifies the editor version sent with the diagnostics.
	version uint32
}

// diagnosticsLane orders diagnostic notifications for one document.
type diagnosticsLane struct {
	// pending is the newest accepted publish not yet taken by the sender, or nil.
	pending *pendingDiagnostics

	// drained closes when the active sender stops and is nil while no sender runs.
	drained chan struct{}

	// accepted is the stamp of the newest accepted publish.
	accepted publishStamp

	// removed records that the document was closed, so the lane is forgotten once its last
	// publish is sent.
	removed bool
}

// diagnosticsPublisher serialises diagnostics for each document.
//
// A newer submission replaces any pending diagnostics before rendering. Submit under the
// workspace lock and flush after releasing it. One sender per document renders and sends
// outside the publisher lock.
type diagnosticsPublisher struct {
	// send delivers one publish to the client.
	send func(ctx context.Context, params *protocol.PublishDiagnosticsParams) error

	// lanes maps each document to its sender and pending diagnostics under mu.
	lanes map[protocol.DocumentURI]*diagnosticsLane

	// mu guards lanes and every lane's fields. It is never held across rendering or sending.
	mu sync.Mutex
}

// submit queues diagnostics unless the document already has a newer stamp. Call flush
// after releasing the workspace lock to send them.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes stamp (publishStamp) which identifies the publish.
// Takes version (uint32) which is the editor version the diagnostics describe.
// Takes render (diagnosticsRenderer) which produces the diagnostics.
// Takes removal (bool) which is true for the publish that clears a closed document.
//
// Returns bool which is false when the publish is older than one already accepted.
//
// Concurrency: Safe for concurrent use, including while the workspace lock is held.
func (p *diagnosticsPublisher) submit(
	uri protocol.DocumentURI,
	stamp publishStamp,
	version uint32,
	render diagnosticsRenderer,
	removal bool,
) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	lane, exists := p.lanes[uri]
	if !exists {
		lane = &diagnosticsLane{pending: nil, drained: nil, accepted: publishStamp{}, removed: false}
		p.lanes[uri] = lane
	}
	if stamp.before(lane.accepted) {
		return false
	}
	lane.accepted = stamp
	lane.pending = &pendingDiagnostics{render: render, stamp: stamp, version: version}
	lane.removed = removal
	return true
}

// flush sends the pending publish of uri, or waits for the lane's active sender to send
// it.
//
// When it returns, the newest publish accepted before the call has been sent or replaced
// by a newer one, unless ctx ended first.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Concurrency: Safe for concurrent use. Must not be called with the workspace lock held,
// because the sender renders and talks to the client.
func (p *diagnosticsPublisher) flush(ctx context.Context, uri protocol.DocumentURI) {
	p.mu.Lock()
	lane, exists := p.lanes[uri]
	if !exists {
		p.mu.Unlock()
		return
	}
	if lane.drained != nil {
		drained := lane.drained
		p.mu.Unlock()
		select {
		case <-drained:
		case <-ctx.Done():
		}
		return
	}
	if lane.pending == nil {
		p.mu.Unlock()
		return
	}
	drained := make(chan struct{})
	lane.drained = drained
	p.mu.Unlock()
	p.drain(ctx, uri, lane, drained)
}

// drain sends a lane's publishes until none is pending, then stops being its sender.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes lane (*diagnosticsLane) which is the lane this goroutine sends for.
// Takes drained (chan struct{}) which is closed when it stops.
//
// Concurrency: Only the lane's active sender may drain it. A rendering panic still
// releases the lane.
func (p *diagnosticsPublisher) drain(ctx context.Context, uri protocol.DocumentURI, lane *diagnosticsLane, drained chan struct{}) {
	finished := false
	defer func() {
		if finished {
			return
		}
		p.mu.Lock()
		lane.drained = nil
		p.mu.Unlock()
		close(drained)
	}()
	for {
		p.mu.Lock()
		next := lane.pending
		if next == nil {
			lane.drained = nil
			if lane.removed && p.lanes[uri] == lane {
				delete(p.lanes, uri)
			}
			p.mu.Unlock()
			finished = true
			close(drained)
			return
		}
		lane.pending = nil
		p.mu.Unlock()
		p.sendOne(ctx, uri, next)
	}
}

// sendOne renders a publish and sends it.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes next (*pendingDiagnostics) which is the publish to send.
func (p *diagnosticsPublisher) sendOne(ctx context.Context, uri protocol.DocumentURI, next *pendingDiagnostics) {
	ctx, l := logger_domain.From(ctx, log)
	diagnostics := next.render(ctx)
	if diagnostics == nil {
		diagnostics = []protocol.Diagnostic{}
	}
	if err := p.send(ctx, &protocol.PublishDiagnosticsParams{
		URI:         uri,
		Version:     next.version,
		Diagnostics: diagnostics,
	}); err != nil {
		l.Error(ctx, "Failed to publish diagnostics", logger_domain.Error(err),
			logger_domain.String(keyURI, uri.Filename()))
	}
}

// newDiagnosticsPublisher creates a publisher that delivers through send.
//
// Takes send (func(ctx context.Context, params *protocol.PublishDiagnosticsParams) error)
// which delivers diagnostics to the client.
//
// Returns *diagnosticsPublisher which has no lanes yet.
func newDiagnosticsPublisher(send func(ctx context.Context, params *protocol.PublishDiagnosticsParams) error) *diagnosticsPublisher {
	return &diagnosticsPublisher{
		send:  send,
		lanes: make(map[protocol.DocumentURI]*diagnosticsLane),
		mu:    sync.Mutex{},
	}
}

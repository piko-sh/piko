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

package lsp_adapters

import (
	"context"
	"errors"
	"time"

	"piko.sh/piko/cmd/pikopls/internal/lsp/gopls_bridge"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/formatter/formatter_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
)

var (
	// errMissingSessionDependency is returned when a language server session lacks a
	// required dependency.
	errMissingSessionDependency = errors.New("missing language server dependency")

	// errNegativeMessageLimit is returned when the message size limit is negative.
	errNegativeMessageLimit = errors.New("the message size limit cannot be negative")

	// errNegativePendingLimit is returned when the pending message limit is negative.
	errNegativePendingLimit = errors.New("the pending message limit cannot be negative")
)

// SessionDependencies supplies the services and settings shared by stdio and TCP
// sessions.
type SessionDependencies struct {
	// CoordinatorService coordinates build and annotation operations.
	CoordinatorService coordinator_domain.CoordinatorService

	// GoScript answers queries in lang="gs" client scripts; nil leaves them unanswered.
	GoScript lsp_domain.GoScriptLanguagePort

	// ComponentFacts provides cached facts about component source.
	ComponentFacts lsp_domain.ComponentFactsPort

	// Resolver resolves module and import paths.
	Resolver resolver_domain.ResolverPort

	// LSPReader reads open documents from the cache and other files from disk.
	LSPReader annotator_domain.FSReaderPort

	// DocCache caches the open documents' contents.
	DocCache *lsp_domain.DocumentCache

	// PathsConfig supplies workspace path settings.
	PathsConfig *config.PathsConfig

	// GoplsManager owns the shared gopls child processes for Go-block requests.
	GoplsManager *gopls_bridge.Manager

	// Memory connects sessions to process memory management when its hooks are set.
	Memory lsp_domain.MemoryHooks

	// ServerVersion is the version reported to clients in serverInfo. Empty falls back to
	// the domain default.
	ServerVersion string

	// SchemaLimits bounds open schema documents and their checks. Zero fields use the domain
	// defaults.
	SchemaLimits lsp_domain.SchemaDocumentLimits

	// MaxMessageBytes limits incoming body bytes and defaults to DefaultMaxMessageBytes when
	// zero.
	MaxMessageBytes int64

	// MaxPendingMessages caps queued and running messages before the client is disconnected.
	// Zero selects DefaultMaxPendingMessages.
	MaxPendingMessages int

	// MaxEditAnalysisWait bounds how long a burst of edits can hold back its analysis. Zero
	// falls back to lsp_domain.DefaultMaxEditAnalysisWait and a negative value leaves it
	// unbounded.
	MaxEditAnalysisWait time.Duration

	// FormattingEnabled controls whether formatting capabilities are advertised.
	FormattingEnabled bool

	// GoplsBridgeEnabled is the process-level default for the Go-block bridge.
	GoplsBridgeEnabled bool
}

// validate reports the first missing dependency or invalid limit.
//
// Returns error which wraps errMissingSessionDependency for a missing service or equals
// errNegativeMessageLimit or errNegativePendingLimit for a negative limit.
func (d *SessionDependencies) validate() error {
	required := []struct {
		name    string
		missing bool
	}{
		{name: "coordinatorService", missing: d.CoordinatorService == nil},
		{name: "componentFacts", missing: d.ComponentFacts == nil},
		{name: "resolver", missing: d.Resolver == nil},
		{name: "docCache", missing: d.DocCache == nil},
		{name: "lspReader", missing: d.LSPReader == nil},
		{name: "pathsConfig", missing: d.PathsConfig == nil},
	}
	for _, dependency := range required {
		if dependency.missing {
			return errors.Join(errMissingSessionDependency, errors.New(dependency.name+" cannot be nil"))
		}
	}
	if d.MaxMessageBytes < 0 {
		return errNegativeMessageLimit
	}
	if d.MaxPendingMessages < 0 {
		return errNegativePendingLimit
	}
	return nil
}

// messageLimit returns the largest message body a session accepts.
//
// Returns int64 which is MaxMessageBytes, or DefaultMaxMessageBytes when unset.
func (d *SessionDependencies) messageLimit() int64 {
	if d.MaxMessageBytes <= 0 {
		return DefaultMaxMessageBytes
	}
	return d.MaxMessageBytes
}

// pendingLimit returns the pending message limit for one connection.
//
// Returns int which is MaxPendingMessages, or DefaultMaxPendingMessages when unset.
func (d *SessionDependencies) pendingLimit() int {
	if d.MaxPendingMessages <= 0 {
		return DefaultMaxPendingMessages
	}
	return d.MaxPendingMessages
}

// newSessionServer builds the language server of one session.
//
// Takes dependencies (*SessionDependencies) which supplies the shared services.
//
// Returns *lsp_domain.Server which serves the session.
func newSessionServer(dependencies *SessionDependencies) *lsp_domain.Server {
	return lsp_domain.NewServer(lsp_domain.ServerDependencies{
		Coordinator:         coordinator_domain.NewEditorAnalysisBuilder(dependencies.CoordinatorService),
		GoScript:            dependencies.GoScript,
		Resolver:            dependencies.Resolver,
		TypeFacts:           NewTypeFactsInspector(),
		ComponentFacts:      dependencies.ComponentFacts,
		DocCache:            dependencies.DocCache,
		FSReader:            dependencies.LSPReader,
		PathsConfig:         dependencies.PathsConfig,
		Formatter:           formatter_domain.NewFormatterService(),
		GoplsManager:        dependencies.GoplsManager,
		FormattingEnabled:   dependencies.FormattingEnabled,
		GoplsBridgeEnabled:  dependencies.GoplsBridgeEnabled,
		ServerVersion:       dependencies.ServerVersion,
		EditAnalysisDelay:   0,
		MaxEditAnalysisWait: dependencies.MaxEditAnalysisWait,
		SchemaLimits:        dependencies.SchemaLimits,
		Clock:               nil,
		Memory:              dependencies.Memory,
	})
}

// drainSessionHandlers cancels a closed connection's handlers and waits up to
// handlerDrainTimeout. A timeout logs a warning and lets session teardown continue.
//
// Takes dispatcher (*orderedDispatcher) which dispatched the connection's messages.
// Takes drainClock (clock.Clock) which times the deadline.
func drainSessionHandlers(ctx context.Context, dispatcher *orderedDispatcher, drainClock clock.Clock) {
	if dispatcher.drain(drainClock, handlerDrainTimeout) {
		return
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "LSP message handlers did not return after the connection closed",
		logger_domain.String("timeout", handlerDrainTimeout.String()))
}

// closeSessionServer closes the server after disconnection and logs any error.
//
// Takes server (*lsp_domain.Server) which served the connection.
func closeSessionServer(ctx context.Context, server *lsp_domain.Server) {
	if err := server.Close(context.WithoutCancel(ctx)); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "LSP session did not close cleanly", logger_domain.Error(err))
	}
}

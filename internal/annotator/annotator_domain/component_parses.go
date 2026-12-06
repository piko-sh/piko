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
	"context"
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultComponentParseFailureLimit bounds how many failed parses are remembered.
	defaultComponentParseFailureLimit = 64
)

// componentParseFailure stores a parse error and any partial component returned with it.
type componentParseFailure struct {
	// component is the partial component the parse produced, or nil.
	component *annotator_dto.ParsedComponent

	// err is the parse error.
	err error
}

// componentParses runs and counts every ParsePK that feeds the component cache, and
// remembers recent failed parses.
//
// The component cache stores only successful parses, so without the failure memo a
// content that does not parse would be parsed again by every consumer of the same build.
type componentParses struct {
	// failures memoises failed parses by cache key.
	failures *boundedmemo.Memo[string, componentParseFailure]

	// calls counts ParsePK runs.
	calls atomic.Uint64
}

// newComponentParses tracks parse attempts and caches failed parses.
//
// Takes failureLimit (int) which sets the maximum number of cached failures. Nonpositive
// values select the memo's default entry limit.
//
// Returns *componentParses which is empty.
func newComponentParses(failureLimit int) *componentParses {
	return &componentParses{
		failures: boundedmemo.New(boundedmemo.WithMaxEntries[string, componentParseFailure](failureLimit)),
		calls:    atomic.Uint64{},
	}
}

// parse returns the parse of one content, running ParsePK unless a recent parse of the
// same key failed.
//
// Takes key (string) which is the component cache key of the content.
// Takes content ([]byte) which is the .pk file content.
// Takes path (string) which is the .pk file path.
// Takes finish (func(component *annotator_dto.ParsedComponent, parseErr error)) which
// completes a freshly parsed component before it is shared, given the parse error.
//
// Returns *annotator_dto.ParsedComponent which is the component, or a partial component
// alongside an error, or nil.
// Returns error when the content does not parse.
func (p *componentParses) parse(
	ctx context.Context,
	key string,
	content []byte,
	path string,
	finish func(component *annotator_dto.ParsedComponent, parseErr error),
) (*annotator_dto.ParsedComponent, error) {
	ctx, l := logger_domain.From(ctx, log)
	if failure, ok := p.failures.Get(key); ok {
		return failure.component, failure.err
	}
	p.calls.Add(1)
	component, _, err := ParsePK(ctx, content, path)
	if component != nil {
		finish(component, err)
	}
	if err != nil && ctx.Err() == nil {
		if rememberErr := p.failures.Put(key, componentParseFailure{component: component, err: err}); rememberErr != nil {
			l.Warn(ctx, "Failed parse could not be remembered; it may be parsed again", logger_domain.Error(rememberErr))
		}
	}
	return component, err
}

// withComponentParses makes cache misses parse through a shared parse ledger, so parses
// are counted and failed parses are not repeated by other consumers of the same content.
//
// Takes parses (*componentParses) which is the ledger, or nil to parse directly.
//
// Returns *GraphBuilder which is the same builder, for chaining.
func (gb *GraphBuilder) withComponentParses(parses *componentParses) *GraphBuilder {
	gb.parses = parses
	return gb
}

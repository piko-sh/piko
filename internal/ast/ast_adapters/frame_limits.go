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

package ast_adapters

import (
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

const (
	// astMaxBytes is the largest template AST frame accepted, 256 MiB.
	astMaxBytes uint64 = 256 << 20

	// astMaxDepth allows paths of up to 20,000 nodes in deeply nested generated templates.
	astMaxDepth uint32 = 20_000

	// astMaxDAGNodes is the most vertices accepted in one recursive AST DAG, 1<<20.
	astMaxDAGNodes uint32 = 1 << 20

	// astMaxDAGExpandedPaths is the most expanded traversals accepted from one AST DAG node,
	// 1<<24.
	astMaxDAGExpandedPaths uint64 = 1 << 24

	// astMaxStringBytes limits a single template string to 64 MiB.
	astMaxStringBytes uint32 = 64 << 20

	// astMaxBlobBytes limits a single byte field, such as prerendered HTML, to 64 MiB.
	astMaxBlobBytes uint32 = 64 << 20

	// astMaxSliceLength limits a single list or map in a template frame to 1<<22 entries.
	astMaxSliceLength uint32 = 1 << 22
)

// FrameLimits bounds the template frames cached on disk and embedded in builds.
type FrameLimits struct {
	// MaxFrameBytes is the largest template frame written or read. Zero or negative uses the
	// default.
	MaxFrameBytes int64
}

var (
	// templateASTDefault holds the limits registered for template frames.
	templateASTDefault = pwkframe.NewRootDefault(template_ast_pwk.SetTemplateASTDefaultLimits,
		func() *wire.VerifyLimits { return astLimits(FrameLimits{}) })

	// diagnosticListDefault holds the limits registered for diagnostics frames.
	diagnosticListDefault = pwkframe.NewRootDefault(template_ast_pwk.SetDiagnosticListDefaultLimits,
		func() *wire.VerifyLimits { return astLimits(FrameLimits{}) })
)

// ConfigureFrameLimits registers the verification limits of every template AST frame
// root.
//
// A frame needs a valid checksum and the reader's exact schema, so a template cached by
// another build reads as a miss. Writers check frames against the same limits. The
// default limits apply on first use when nothing calls it.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
func ConfigureFrameLimits(limits FrameLimits) {
	templateASTDefault.Set(astLimits(limits))
	diagnosticListDefault.Set(astLimits(limits))
}

// TemplateASTFrameLimits returns a copy of the limits registered for template AST frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TemplateASTFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return templateASTDefault.Limits(options...)
}

// DiagnosticListFrameLimits returns a copy of the limits registered for diagnostic list
// frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func DiagnosticListFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return diagnosticListDefault.Limits(options...)
}

// astLimits returns the verification limits of template AST frames.
//
// The preset requires a valid checksum and the exact schema fingerprint. It permits
// frames up to 256 MiB, strings and byte fields up to 64 MiB, lists and maps up to 1<<22
// entries and paths up to 20,000 nodes deep. Shared trees may contain up to 1<<20 nodes
// and 1<<24 expanded paths per node.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
// Takes options (...wire.VerifyOption) which are applied after the preset, so tests can
// tighten a limit.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func astLimits(limits FrameLimits, options ...wire.VerifyOption) *wire.VerifyLimits {
	maxBytes := astMaxBytes
	if limits.MaxFrameBytes > 0 {
		maxBytes = safeconv.Int64ToUint64(limits.MaxFrameBytes)
	}
	return pwkframe.CacheLimits(append([]wire.VerifyOption{
		wire.WithMaxBytes(maxBytes),
		wire.WithMaxDepth(astMaxDepth),
		wire.WithMaxDAGNodes(astMaxDAGNodes),
		wire.WithMaxDAGExpandedPaths(astMaxDAGExpandedPaths),
		wire.WithMaxStringBytes(astMaxStringBytes),
		wire.WithMaxBlobBytes(astMaxBlobBytes),
		wire.WithMaxSliceLength(astMaxSliceLength),
	}, options...)...)
}

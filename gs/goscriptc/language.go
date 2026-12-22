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

package goscriptc

import (
	"context"
	"fmt"

	gs "github.com/piko-sh/goscript"

	"piko.sh/piko/internal/clientscript"
)

// Span is a byte range in a host file.
type Span struct {
	// File names the host file, or another file for a declaration outside it (the
	// piko.sh/pkc module).
	File string

	// Start is the byte offset where the range starts.
	Start int

	// End is the byte offset where the range ends.
	End int

	// InHost reports whether the range lies in the requested host file.
	InHost bool
}

// Completion is one completion candidate.
type Completion struct {
	// Name is the shown name.
	Name string

	// Kind is goscript's kind, such as "func" or "field".
	Kind string

	// Detail is the type or signature.
	Detail string

	// Insert is the text to insert.
	Insert string
}

// Language answers editor queries on the lang="gs" script of a host file, in host-file
// byte offsets, through the goscript SDK's queries on the same host unit the build
// uses. It is the language service piko's editor server routes gs blocks to.
type Language struct {
	backend *Backend
}

// NewLanguage returns the language service of backend.
func NewLanguage(backend *Backend) *Language {
	return &Language{backend: backend}
}

// query runs f on a snapshot of the request's host unit. The request names the host
// file; offset is a byte offset in it.
func (l *Language) query(ctx context.Context, request *clientscript.Request, f func(*gs.Snapshot, string) error) error {
	hostFile, packagePath, _ := l.backend.unitNames(request)
	workspace, snapshot, err := l.backend.apply(ctx, request, hostFile, packagePath)
	if err != nil {
		return err
	}
	defer func() { _ = workspace.Close() }()
	defer snapshot.Release()
	return f(snapshot, hostFile)
}

// span converts a goscript span.
func span(value gs.Span, hostFile string) Span {
	return Span{File: value.File, Start: value.Start, End: value.End, InHost: value.File == hostFile}
}

// Hover returns the hover text at offset and the range it describes.
func (l *Language) Hover(ctx context.Context, request *clientscript.Request, offset int) (string, Span, bool, error) {
	var text string
	var at Span
	var ok bool
	err := l.query(ctx, request, func(snapshot *gs.Snapshot, hostFile string) error {
		info, found, err := snapshot.Hover(ctx, gs.Cursor{File: hostFile, Offset: offset})
		if err != nil || !found {
			return err
		}
		text, at, ok = info.Text, span(info.Span, hostFile), true
		return nil
	})
	if err != nil {
		return "", Span{}, false, fmt.Errorf("goscript hover: %w", err)
	}
	return text, at, ok, nil
}

// Definition returns the declaration of the name at offset.
func (l *Language) Definition(ctx context.Context, request *clientscript.Request, offset int) (Span, bool, error) {
	var at Span
	var ok bool
	err := l.query(ctx, request, func(snapshot *gs.Snapshot, hostFile string) error {
		location, found, err := snapshot.Definition(ctx, gs.Cursor{File: hostFile, Offset: offset})
		if err != nil || !found {
			return err
		}
		at, ok = span(location, hostFile), true
		return nil
	})
	if err != nil {
		return Span{}, false, fmt.Errorf("goscript definition: %w", err)
	}
	return at, ok, nil
}

// Complete returns the completions at offset.
func (l *Language) Complete(ctx context.Context, request *clientscript.Request, offset int) ([]Completion, error) {
	var items []Completion
	err := l.query(ctx, request, func(snapshot *gs.Snapshot, hostFile string) error {
		found, err := snapshot.Complete(ctx, gs.Cursor{File: hostFile, Offset: offset})
		for _, item := range found {
			items = append(items, Completion{Name: item.Name, Kind: item.Kind, Detail: item.Detail, Insert: item.InsertText})
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("goscript completion: %w", err)
	}
	return items, nil
}

// Diagnostics returns the editor diagnostics of the script, positioned in the host
// file.
func (l *Language) Diagnostics(ctx context.Context, request *clientscript.Request) ([]clientscript.Diagnostic, error) {
	var out []clientscript.Diagnostic
	err := l.query(ctx, request, func(snapshot *gs.Snapshot, hostFile string) error {
		found, err := snapshot.EditorDiagnostics(ctx)
		if err != nil {
			return err
		}
		out = convert(request, hostFile, found, clientscript.SeverityError)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("goscript diagnostics: %w", err)
	}
	return out, nil
}

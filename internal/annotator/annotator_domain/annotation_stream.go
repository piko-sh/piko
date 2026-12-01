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
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// componentSinkPanicComponent names a panicking component sink in the panic log.
	componentSinkPanicComponent = "annotator.AnnotatedComponentSink"
)

// WithAnnotatedComponentSink delivers an event to sink as each component's per-component
// annotation finishes.
//
// Events carry the sink's generation and arrive before the project-wide stages run. The
// final result is unchanged. Several sinks may be supplied.
//
// Takes sink (annotator_dto.AnnotatedComponentSink) which receives the events.
//
// Returns AnnotationOption which adds the sink.
func WithAnnotatedComponentSink(sink annotator_dto.AnnotatedComponentSink) AnnotationOption {
	return func(o *annotationOptions) {
		if sink.Deliver == nil {
			return
		}
		o.componentSinks = append(o.componentSinks, sink)
	}
}

// streamAnnotatedComponent delivers a finished component to each sink on the annotation
// worker.
//
// A slow sink delays the worker. If a sink panics, the worker logs the failure and its
// stack, keeps the component result and continues with the remaining sinks.
//
// Takes component (*annotator_dto.VirtualComponent) which was annotated.
// Takes jobResult (*annotationJobResult) which holds its result and diagnostics.
func (o *annotationOptions) streamAnnotatedComponent(ctx context.Context, component *annotator_dto.VirtualComponent, jobResult *annotationJobResult) {
	if o == nil || len(o.componentSinks) == 0 || component == nil || jobResult == nil {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	sourcePath := ""
	if component.Source != nil {
		sourcePath = component.Source.SourcePath
	}
	for _, sink := range o.componentSinks {
		event := &annotator_dto.AnnotatedComponentEvent{
			Result:      jobResult.result,
			HashedName:  component.HashedName,
			SourcePath:  sourcePath,
			Diagnostics: jobResult.diagnostics,
			EntryKey:    "",
			Generation:  sink.Generation,
		}
		err := goroutine.SafeCall(ctx, componentSinkPanicComponent, func() error {
			sink.Deliver(event)
			return nil
		})
		if err != nil {
			l.Warn(ctx, "Annotated component sink failed, keeping the component's result",
				logger_domain.String(logKeyPath, sourcePath),
				logger_domain.Uint64("generation", sink.Generation),
				logger_domain.Error(err))
		}
	}
}

// streamOrder orders components by hashed name, giving priority to those requested by the
// sink.
//
// Takes components (map[string]*annotator_dto.VirtualComponent) which are the components
// to annotate.
//
// Returns []*annotator_dto.VirtualComponent which lists them in start order.
func (o *annotationOptions) streamOrder(components map[string]*annotator_dto.VirtualComponent) []*annotator_dto.VirtualComponent {
	ordered := make([]*annotator_dto.VirtualComponent, 0, len(components))
	for _, hashedName := range slices.Sorted(maps.Keys(components)) {
		ordered = append(ordered, components[hashedName])
	}
	if o == nil || len(o.componentSinks) == 0 {
		return ordered
	}
	first := make(map[string]bool, len(o.componentSinks))
	for _, sink := range o.componentSinks {
		if sink.FirstSourcePath != "" {
			first[sink.FirstSourcePath] = true
		}
	}
	if len(first) == 0 {
		return ordered
	}
	slices.SortStableFunc(ordered, func(a, b *annotator_dto.VirtualComponent) int {
		return boolRank(!waitedOn(a, first)) - boolRank(!waitedOn(b, first))
	})
	return ordered
}

// waitedOn reports whether a sink waits on a component.
//
// Takes component (*annotator_dto.VirtualComponent) which is checked.
// Takes first (map[string]bool) which holds the source paths sinks wait on.
//
// Returns bool which is true when the component's source path is among them.
func waitedOn(component *annotator_dto.VirtualComponent, first map[string]bool) bool {
	return component != nil && component.Source != nil && first[component.Source.SourcePath]
}

// boolRank maps false to 0 and true to 1.
//
// Takes value (bool) which is mapped.
//
// Returns int which is the rank.
func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}

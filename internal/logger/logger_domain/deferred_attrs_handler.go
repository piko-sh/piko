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

package logger_domain

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

const (
	// deferredAttrsPanicKey names the attribute added to every record of a handler whose
	// base panicked while applying the deferred attributes.
	deferredAttrsPanicKey = "deferred_attrs_panic"
)

// deferredAttrsHandler applies attributes when the first record or group needs them.
//
// LogValuer values are resolved when added. Other values may be formatted later, so
// callers must not mutate maps, pointers or other shared values after With.
type deferredAttrsHandler struct {
	// base is the handler the attributes are applied to.
	base slog.Handler

	// resolved is base with the attributes applied, built on first use.
	resolved slog.Handler

	// applyPanic holds the panic message if the base handler failed to apply the attributes.
	applyPanic string

	// applyPanicStack holds the stack captured when the base handler panicked.
	applyPanicStack string

	// attrs are the attributes not yet applied.
	attrs []slog.Attr

	// once guards building resolved.
	once sync.Once

	// warnOnce guards the single warning that reports the panic's stack.
	warnOnce sync.Once
}

// withDeferredAttrs returns a handler that applies attrs to base when it first handles a
// record.
//
// Takes base (slog.Handler) which is the handler to extend.
// Takes attrs ([]slog.Attr) which are the attributes to apply.
//
// Returns slog.Handler which applies the deferred attributes, or is base when attrs is
// empty.
func withDeferredAttrs(base slog.Handler, attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return base
	}
	resolvedAttrs := resolveAttrs(attrs)
	if deferred, ok := base.(*deferredAttrsHandler); ok {
		base = deferred.base
		resolvedAttrs = slices.Concat(deferred.attrs, resolvedAttrs)
	}
	return &deferredAttrsHandler{
		base:            base,
		resolved:        nil,
		applyPanic:      "",
		applyPanicStack: "",
		attrs:           resolvedAttrs,
		once:            sync.Once{},
		warnOnce:        sync.Once{},
	}
}

// Enabled reports whether the base handler accepts records at level.
//
// Takes level (slog.Level) which is the record level.
//
// Returns bool which is the base handler's answer.
func (h *deferredAttrsHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

// Handle applies deferred attributes once and forwards the record.
//
// If applying the attributes panics, records carry the panic message. When warnings are
// enabled on the first such record, the base handler also receives the stack once.
//
// Takes record (slog.Record) which is the record to handle.
//
// Returns error which joins any failures from logging the warning and the record.
func (h *deferredAttrsHandler) Handle(ctx context.Context, record slog.Record) error { //nolint:gocritic // slog.Handler requires the record by value
	handler := h.handler()
	if h.applyPanic == "" {
		return handler.Handle(ctx, record)
	}

	var warnErr error
	h.warnOnce.Do(func() {
		warnErr = h.warnApplyPanic(ctx)
	})
	record = record.Clone()
	record.AddAttrs(slog.String(deferredAttrsPanicKey, h.applyPanic))
	return errors.Join(warnErr, handler.Handle(ctx, record))
}

// WithAttrs defers more attributes.
//
// Takes attrs ([]slog.Attr) which are the attributes to add.
//
// Returns slog.Handler which defers all of them.
func (h *deferredAttrsHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return withDeferredAttrs(h, attrs)
}

// WithGroup applies the deferred attributes before opening the group, since they belong
// outside it.
//
// Takes name (string) which is the group name.
//
// Returns slog.Handler which is the resolved handler with the group.
func (h *deferredAttrsHandler) WithGroup(name string) slog.Handler {
	return h.handler().WithGroup(name)
}

// handler applies the deferred attributes once. If the base handler panics, subsequent
// records use the base handler and carry the panic message.
//
// Returns slog.Handler which handles records after initialisation.
func (h *deferredAttrsHandler) handler() slog.Handler {
	h.once.Do(h.apply)
	return h.resolved
}

// apply builds the resolved handler, recovering from a panic in the base handler.
func (h *deferredAttrsHandler) apply() {
	defer func() {
		if recovered := recover(); recovered != nil {
			h.resolved = h.base
			h.applyPanic = fmt.Sprint(recovered)
			h.applyPanicStack = string(debug.Stack())
		}
	}()
	h.resolved = h.base.WithAttrs(h.attrs)
}

// warnApplyPanic logs the panic and its stack when the base handler accepts warnings.
//
// Returns error when the base handler fails.
func (h *deferredAttrsHandler) warnApplyPanic(ctx context.Context) error {
	if !h.base.Enabled(ctx, slog.LevelWarn) {
		return nil
	}
	warning := slog.NewRecord(time.Now(), slog.LevelWarn, "logger handler panicked while applying attributes", 0)
	warning.AddAttrs(
		slog.String(deferredAttrsPanicKey, h.applyPanic),
		slog.String("stack_trace", h.applyPanicStack),
	)
	return h.base.Handle(ctx, warning)
}

// resolveAttrs copies attributes with every LogValuer value resolved, including those
// nested in groups.
//
// Takes attrs ([]slog.Attr) which are the attributes to copy.
//
// Returns []slog.Attr which holds the resolved copies.
func resolveAttrs(attrs []slog.Attr) []slog.Attr {
	resolved := make([]slog.Attr, len(attrs))
	for index, attr := range attrs {
		resolved[index] = resolveAttr(attr)
	}
	return resolved
}

// attrsNeedResolving detects attributes that hold a LogValuer or a group.
//
// Takes attrs ([]slog.Attr) which are the attributes to check.
//
// Returns bool which is true when resolving would change an attribute.
func attrsNeedResolving(attrs []slog.Attr) bool {
	for _, attr := range attrs {
		switch attr.Value.Kind() {
		case slog.KindLogValuer, slog.KindGroup:
			return true
		default:
		}
	}
	return false
}

// resolveAttr resolves one attribute's LogValuer value and those nested in its group.
//
// Takes attr (slog.Attr) which is the attribute to resolve.
//
// Returns slog.Attr which holds the resolved value.
func resolveAttr(attr slog.Attr) slog.Attr {
	attr.Value = attr.Value.Resolve()
	if attr.Value.Kind() == slog.KindGroup {
		attr.Value = slog.GroupValue(resolveAttrs(attr.Value.Group())...)
	}
	return attr
}

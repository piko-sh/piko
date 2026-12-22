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

/**
 * Optional instrumentation shared by the independently built runtime bundles.
 *
 * Every helper first asks for the shared tracer. When tracing is off it returns
 * at once, without reading a clock or allocating a closure.
 */

/** Causal context that a host or the framework attaches to trace entries. */
export interface DebugContext {
    /** Identifier of the host debugging session. */
    session?: string;
    /** Sequence number of the current navigation. */
    navigation?: number;
    /** Identifier of the user input that caused the work. */
    input_id?: number | string;
    /** Label of the operation in progress. */
    operation?: string;
    /** Name of the client that set the context. */
    client?: string;
    /** Host monotonic clock reading in nanoseconds. */
    host_mono_ns?: number | string;
    /** Correlation identifier sent with framework requests. */
    request_id?: string;
    /** W3C trace identifier (32 lowercase hex digits). */
    trace_id?: string;
    /** W3C span identifier (16 lowercase hex digits). */
    span_id?: string;
}

/** The part of the shared tracer that the runtime bundles call. */
export interface DebugTracer {
    /** Reports whether tracing is on. */
    isEnabled(): boolean;
    /** Records a finished span; a null context means the cause is unknown. */
    recordSpan(name: string, duration: number, detail?: string, context?: DebugContext | null): void;
    /** Returns the context that new work should inherit. */
    captureContext(): DebugContext | undefined;
    /** Runs the callback with the given context as the current one. */
    withContext<T>(context: DebugContext | undefined, callback: () => T): T;
    /** Records a point in time with no duration. */
    mark(name: string, detail?: string): void;
    /** Adds to the count of DOM operations of the given kind. */
    countDOM(kind: string, count?: number): void;
    /** Starts counting DOM operations for a component render. */
    beginDOM(component: string): (() => void) | undefined;
}

// Each independently loaded bundle keeps the same slot, including bundles evaluated
// before core. Enabling or disabling tracing changes the slot once for all bundles.
const runtimeKey = Symbol.for('piko.debug.trace.runtime/1');
type TraceRuntime = {active: DebugTracer | undefined};
const runtimes = globalThis as unknown as Record<symbol, TraceRuntime | undefined>;
export const traceRuntime: TraceRuntime = runtimes[runtimeKey] ??= {active: undefined};

/** Request header that carries the correlation identifier. */
const CORRELATION_HEADER = 'X-Piko-Debug-Correlation';

/** Longest correlation prefix built from the context, before the sequence suffix. */
const MAX_CORRELATION_PREFIX_LENGTH = 220;

/** Longest correlation identifier sent, including the sequence suffix. */
const MAX_CORRELATION_LENGTH = 256;

/** Characters that may not appear in a correlation identifier. */
const UNSAFE_CORRELATION_CHARACTERS = /[^A-Za-z0-9._:-]/gu;

/** First code unit of a UTF-16 high surrogate. */
const HIGH_SURROGATE_START = 0xd800;

/** Last code unit of a UTF-16 high surrogate. */
const HIGH_SURROGATE_END = 0xdbff;

/** Matches a W3C trace identifier. */
const TRACE_ID_PATTERN = /^[0-9a-f]{32}$/;

/** Matches a W3C span identifier. */
const SPAN_ID_PATTERN = /^[0-9a-f]{16}$/;

/** Sequence number that keeps correlation identifiers unique within the page. */
let requestSequence = 0;

/**
 * Cuts a string to at most maxLength UTF-16 code units without splitting a
 * surrogate pair.
 *
 * @param value - The string to cut.
 * @param maxLength - The largest number of code units to keep.
 * @returns The cut string.
 */
export function truncateText(value: string, maxLength: number): string {
    if (value.length <= maxLength) {
        return value;
    }
    let end = Math.max(0, maxLength);
    const lastCode = value.charCodeAt(end - 1);
    if (end > 0 && lastCode >= HIGH_SURROGATE_START && lastCode <= HIGH_SURROGATE_END) {
        end--;
    }
    return value.slice(0, end);
}

/**
 * Returns the shared tracer when tracing is on.
 *
 * @returns The tracer, or undefined when tracing is off or no tracer is loaded.
 */
export function debugTracer(): DebugTracer | undefined {
    return traceRuntime.active;
}

/**
 * Starts a span. Disabled instrumentation reads no clock and allocates no closure.
 *
 * @param name - The span name.
 * @param detail - Optional short detail, such as a component tag name.
 * @returns A function that ends the span, or undefined when tracing is off.
 */
export function debugSpan(name: string, detail?: string): (() => void) | undefined {
    const tracer = debugTracer();
    if (!tracer) {
        return undefined;
    }
    const start = performance.now();
    const context = tracer.captureContext() ?? null;
    return () => {
        tracer.recordSpan(name, performance.now() - start, detail, context);
    };
}

/**
 * Records a point in time with no duration.
 *
 * @param name - The marker name.
 * @param detail - Optional short detail.
 */
export function debugMark(name: string, detail?: string): void {
    debugTracer()?.recordSpan(name, 0, detail);
}

/**
 * Binds the current context to a framework-owned callback. Promise and timer
 * globals are never replaced.
 *
 * @param callback - The callback to bind.
 * @returns The callback itself when tracing is off, or a wrapper that restores the context.
 */
export function debugBind<T extends (...args: never[]) => unknown>(callback: T): T {
    const tracer = debugTracer();
    if (!tracer) {
        return callback;
    }
    const context = tracer.captureContext();
    return function(this: unknown, ...args: Parameters<T>): ReturnType<T> {
        return tracer.withContext(context, () => callback.apply(this, args)) as ReturnType<T>;
    } as T;
}

/**
 * Returns the context that new work should inherit.
 *
 * @returns The current context, or undefined when tracing is off.
 */
export function debugContext(): DebugContext | undefined {
    return debugTracer()?.captureContext();
}

/**
 * Runs a callback with the given context as the current one.
 *
 * @param context - The context to apply.
 * @param callback - The work to run.
 * @returns The callback's result.
 */
export function debugRun<T>(context: DebugContext | undefined, callback: () => T): T {
    const tracer = debugTracer();
    return tracer ? tracer.withContext(context, callback) : callback();
}

/**
 * Counts a DOM operation for the render in progress.
 *
 * @param kind - The operation kind, such as insertBefore.
 * @param count - How many operations to add.
 */
export function debugDOM(kind: string, count = 1): void {
    debugTracer()?.countDOM(kind, count);
}

/**
 * Starts counting DOM operations for a component render.
 *
 * @param component - The component tag name.
 * @returns A function that ends the count, or undefined when tracing is off.
 */
export function debugDOMSpan(component: string): (() => void) | undefined {
    return debugTracer()?.beginDOM(component);
}

/**
 * Builds a correlation identifier that is always a valid header value.
 *
 * @param context - The captured context.
 * @returns The identifier, or an empty string when nothing usable is left.
 */
function buildCorrelationID(context: DebugContext): string {
    let candidate: string;
    if (context.request_id === undefined) {
        const parts = [context.session, context.navigation, context.input_id, context.operation]
            .filter(part => part !== undefined)
            .join('.');
        candidate = `${truncateText(parts, MAX_CORRELATION_PREFIX_LENGTH)}.${++requestSequence}`;
    } else {
        candidate = context.request_id;
    }
    return candidate.replace(UNSAFE_CORRELATION_CHARACTERS, '_').slice(0, MAX_CORRELATION_LENGTH);
}

/**
 * Adds a W3C traceparent header when the host supplied valid identifiers and
 * the request does not carry one already.
 *
 * @param headers - The headers to update.
 * @param context - The captured context.
 */
function addTraceParent(headers: Headers, context: DebugContext): void {
    if (headers.has('traceparent')) {
        return;
    }
    const traceID = context.trace_id ?? '';
    const spanID = context.span_id ?? '';
    if (TRACE_ID_PATTERN.test(traceID) && SPAN_ID_PATTERN.test(spanID)) {
        headers.set('traceparent', `00-${traceID}-${spanID}-01`);
    }
}

/**
 * Adds correlation headers to a framework-owned, same-origin request. An
 * existing traceparent is never overwritten. Diagnostics never break the
 * request: if the headers cannot be built, the original headers are returned.
 *
 * @param url - The request URL.
 * @param headers - The request headers.
 * @returns The headers to send.
 */
export function debugRequest(url: string, headers: HeadersInit | undefined): HeadersInit | undefined {
    const tracer = debugTracer();
    if (!tracer) {
        return headers;
    }
    let target: URL;
    try {
        target = new URL(url, location.href);
    } catch {
        return headers;
    }
    if (target.origin !== location.origin) {
        return headers;
    }
    const context = tracer.captureContext();
    if (!context) {
        return headers;
    }
    try {
        const result = new Headers(headers);
        const requestID = buildCorrelationID(context);
        if (requestID !== '' && !result.has(CORRELATION_HEADER)) {
            result.set(CORRELATION_HEADER, requestID);
        }
        tracer.recordSpan('request.initiated', 0, target.pathname, {...context, request_id: result.get(CORRELATION_HEADER) ?? requestID});
        addTraceParent(result, context);
        return result;
    } catch {
        return headers;
    }
}

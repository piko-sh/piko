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

import {traceRuntime, truncateText, type DebugContext} from '../../../shared/utils/debugTrace';

/** Configuration options for the tracer. */
export interface TraceConfig {
    /** Traces partial reloads (default: true). */
    partialReloads: boolean;
    /** Traces event emissions and listeners (default: true). */
    events: boolean;
    /** Traces handler executions (default: true). */
    handlers: boolean;
    /** Traces SSE connections (default: true). */
    sse: boolean;
}

/** A single trace log entry. */
export interface TraceEntry {
    /** Entry type. */
    type: 'partial' | 'event' | 'handler' | 'sse' | 'runtime' | 'marker';
    /** Entry name/identifier. */
    name: string;
    /** Duration in milliseconds (if applicable). */
    duration?: number;
    /** Timestamp when the entry was created. */
    timestamp: number;
    /** Explicit causal context; absence means unknown, not the last interaction. */
    context?: DebugContext;
    /** Position of a marker in the order of all markers recorded on the page. */
    sequence?: number;
    /** Additional metadata. */
    metadata?: Record<string, unknown>;
}

/** Aggregated metrics for a traced item. */
export interface TraceMetrics {
    /** Number of times this item was traced. */
    count: number;
    /** Average duration in milliseconds. */
    avgDuration: number;
    /** Maximum duration in milliseconds. */
    maxDuration: number;
    /** Minimum duration in milliseconds. */
    minDuration: number;
}

/** A point in time recorded by the tracer. */
export interface TraceMarker {
    /** Marker name. */
    name: string;
    /** Position of the marker in the order of all markers recorded on the page. */
    sequence: number;
    /** Wall-clock time in milliseconds. */
    timestamp: number;
    /** Optional short detail. */
    detail?: string;
    /** Context captured when the marker was recorded. */
    context?: DebugContext;
}

/** A bounded copy of the tracer's state for external inspection. */
export interface TraceSnapshot {
    /** Format identifier of the snapshot. */
    schema: string;
    /** Retained entries, oldest first. */
    entries: TraceEntry[];
    /** Number of entries dropped because the buffer was full. */
    dropped: number;
    /** Whether tracing is on. */
    enabled: boolean;
    /** Retained markers, oldest first. */
    markers: TraceMarker[];
    /** Number of markers dropped because the buffer was full. */
    marker_dropped: number;
    /** Sequence number of the latest marker. */
    sequence: number;
    /** Description of the clocks used for timestamps and durations. */
    clock: string;
}

/** The tracer as published on the global debug symbol for external tools. */
export interface TraceInspectionHandle {
    /** Version of the methods on this handle. */
    readonly hookVersion: 1;
    /** Reports whether tracing is on. */
    isEnabled(): boolean;
    /** Turns tracing on and holds it on for the inspection host (see createInspectionHandle). */
    enable(config?: Partial<TraceConfig>): void;
    /** Turns tracing off. */
    disable(): void;
    /** Clears all retained entries and markers. */
    clear(): void;
    /** Returns a bounded copy of the tracer's state. */
    snapshot(): TraceSnapshot;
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

/** Maximum number of trace entries to keep in memory. */
const MAX_TRACE_ENTRIES = 1000;

/** Maximum number of markers to keep in memory. */
const MAX_TRACE_MARKERS = 256;

/** Longest span or marker name kept, in UTF-16 code units. */
const MAX_SPAN_NAME = 128;

/** Longest span detail kept, in UTF-16 code units. */
const MAX_SPAN_DETAIL = 256;

/** Longest host context string kept, in UTF-16 code units. */
const MAX_CONTEXT_STRING = 256;

/** Longest component name kept in a DOM count entry, in UTF-16 code units. */
const MAX_COMPONENT_NAME = 128;

/** Largest number of values copied from one metadata object. */
const MAX_METADATA_NODES = 128;

/** Deepest level of nesting copied from metadata. */
const MAX_METADATA_DEPTH = 3;

/** Largest number of keys copied from one metadata object. */
const MAX_METADATA_KEYS = 32;

/** Longest metadata string or key kept, in UTF-16 code units. */
const MAX_METADATA_STRING = 256;

/** Longest metadata key kept, in UTF-16 code units. */
const MAX_METADATA_KEY = 128;

/** Context keys copied from the host's context object. */
const HOST_CONTEXT_KEYS = ['session', 'navigation', 'input_id', 'operation', 'client', 'host_mono_ns', 'request_id', 'trace_id', 'span_id'] as const;

/** Global symbol under which a host tool may place its context object. */
const HOST_CONTEXT_KEY = Symbol.for('piko.debug.context');

/** Global symbol under which the tracer is published for external tools. */
const TRACE_KEY = Symbol.for('piko.debug.trace');

/**
 * Fixed-capacity list that overwrites its oldest item once full, so adding an
 * item never copies the list.
 */
class BoundedLog<T> {
    /** Stored items; once full, the oldest item sits at start. */
    private items: T[] = [];
    /** Index of the oldest item once the list is full. */
    private start = 0;

    /**
     * Creates an empty log.
     *
     * @param capacity - The largest number of items kept.
     */
    constructor(private readonly capacity: number) {}

    /**
     * Adds an item, overwriting the oldest one when the log is full.
     *
     * @param item - The item to add.
     * @returns True when an older item was dropped to make room.
     */
    push(item: T): boolean {
        if (this.items.length < this.capacity) {
            this.items.push(item);
            return false;
        }
        this.items[this.start] = item;
        this.start = (this.start + 1) % this.capacity;
        return true;
    }

    /**
     * Returns the items, oldest first.
     *
     * @returns A new array holding the items.
     */
    toArray(): T[] {
        if (this.start === 0) {
            return [...this.items];
        }
        return [...this.items.slice(this.start), ...this.items.slice(0, this.start)];
    }

    /**
     * Returns the items in storage order, for work where order does not matter.
     *
     * @returns The stored items; callers must not change the array.
     */
    unordered(): readonly T[] {
        return this.items;
    }

    /** Removes every item. */
    clear(): void {
        this.items = [];
        this.start = 0;
    }
}

/**
 * Copies only data descriptors; getters, functions, toJSON and unbounded
 * object graphs are never read or kept.
 *
 * @param input - The value to copy.
 * @returns A bounded copy of the value.
 */
function boundedMetadata(input: unknown): unknown {
    let budget = MAX_METADATA_NODES;
    const seen = new WeakSet<object>();
    function copy(value: unknown, depth: number): unknown {
        if (--budget < 0) {
            return '[truncated]';
        }
        if (typeof value === 'string') {
            return truncateText(value, MAX_METADATA_STRING);
        }
        if (value === null || typeof value === 'number' || typeof value === 'boolean' || value === undefined) {
            return value;
        }
        if (typeof value !== 'object') {
            return `[${typeof value}]`;
        }
        if (depth >= MAX_METADATA_DEPTH || seen.has(value)) {
            return '[object]';
        }
        seen.add(value);
        const result: Record<string, unknown> = Object.create(null) as Record<string, unknown>;
        try {
            for (const key of Object.getOwnPropertyNames(value).slice(0, MAX_METADATA_KEYS)) {
                if (budget <= 0) {
                    break;
                }
                const descriptor = Object.getOwnPropertyDescriptor(value, key);
                result[truncateText(key, MAX_METADATA_KEY)] = descriptor && 'value' in descriptor ? copy(descriptor.value, depth + 1) : '[accessor]';
            }
        } catch {
            return '[uninspectable]';
        }
        return result;
    }
    return copy(input, 0);
}

/** Opt-in tracer for debugging partial and island interactions. */
class PKTracer {
    /** Whether tracing is currently enabled. */
    private enabled = false;
    /**
     * Whether an inspection tool (the host's piko.trace.start) holds the tracer on. While
     * it does, a disable from the page's own lifecycle is ignored: the page's boot turns
     * its tracer off once, and an inspection enable that did not survive the boot could
     * never record the mount. disableInspection releases the hold.
     */
    private inspectionHeld = false;
    /** Current trace configuration. */
    private config: TraceConfig = {
        partialReloads: true,
        events: true,
        handlers: true,
        sse: true
    };
    /** Collected trace entries. */
    private entries = new BoundedLog<TraceEntry>(MAX_TRACE_ENTRIES);
    /** Number of entries dropped since the last clear because the buffer was full. */
    private dropped = 0;
    /** Sequence number of the latest marker; never reset, so it stays unique after a clear. */
    private sequence = 0;
    /** Recently recorded markers. */
    private markers = new BoundedLog<TraceMarker>(MAX_TRACE_MARKERS);
    /** Number of markers dropped since the last clear because the buffer was full. */
    private markerDropped = 0;
    /** Context applied by withContext while its callback runs. */
    private currentContext: DebugContext | undefined;
    /** Whether a withContext callback is running. */
    private contextActive = false;
    /** DOM operation counts for the render in progress, if any. */
    private dom: Record<string, number> | undefined;

    /**
     * Returns the context that new work should inherit: the one applied by
     * withContext, or else a copy of the host's context object.
     *
     * @returns The context, or undefined when tracing is off or none is set.
     */
    captureContext(): DebugContext | undefined {
        if (!this.enabled) {
            return undefined;
        }
        if (this.contextActive) {
            return this.currentContext;
        }
        const source = (globalThis as unknown as Record<symbol, unknown>)[HOST_CONTEXT_KEY];
        if (!source || typeof source !== 'object') {
            return undefined;
        }
        const result: Record<string, string | number> = {};
        // Descriptors avoid invoking application getters. Host context is a plain owned DTO.
        for (const key of HOST_CONTEXT_KEYS) {
            const descriptor = Object.getOwnPropertyDescriptor(source, key);
            if (!descriptor || !('value' in descriptor)) {
                continue;
            }
            const value: unknown = descriptor.value;
            if (typeof value === 'string') {
                result[key] = truncateText(value, MAX_CONTEXT_STRING);
            } else if (typeof value === 'number') {
                result[key] = value;
            }
        }
        return result as DebugContext;
    }

    /**
     * Runs a callback with the given context as the current one. The context
     * is restored before a returned Promise settles, so concurrent tasks cannot
     * inherit it.
     *
     * @param context - The context to apply.
     * @param callback - The work to run.
     * @returns The callback's result.
     */
    withContext<T>(context: DebugContext | undefined, callback: () => T): T {
        const previous = this.currentContext;
        const active = this.contextActive;
        this.currentContext = context;
        this.contextActive = true;
        try {
            return callback();
        } finally {
            this.currentContext = previous;
            this.contextActive = active;
        }
    }

    /**
     * Records a point in time with no duration.
     *
     * @param name - The marker name.
     * @param detail - Optional short detail.
     */
    mark(name: string, detail?: string): void {
        if (!this.enabled) {
            return;
        }
        const marker: TraceMarker = {
            name: truncateText(name, MAX_SPAN_NAME),
            sequence: ++this.sequence,
            timestamp: Date.now(),
            detail: detail === undefined ? undefined : truncateText(detail, MAX_SPAN_DETAIL),
            context: this.captureContext()
        };
        if (this.markers.push(marker)) {
            this.markerDropped++;
        }
        this.addEntry({type: 'marker', ...marker});
    }

    /**
     * Adds to the count of DOM operations of the given kind for the render in
     * progress.
     *
     * @param kind - The operation kind, such as insertBefore.
     * @param count - How many operations to add.
     */
    countDOM(kind: string, count = 1): void {
        if (this.enabled && this.dom) {
            this.dom[kind] = (this.dom[kind] ?? 0) + count;
        }
    }

    /**
     * Starts counting DOM operations for a component render.
     *
     * @param component - The component tag name.
     * @returns A function that ends the count and records it, or undefined when tracing is off.
     */
    beginDOM(component: string): (() => void) | undefined {
        if (!this.enabled) {
            return undefined;
        }
        const previous = this.dom;
        const counts: Record<string, number> = {};
        this.dom = counts;
        const context = this.captureContext();
        return () => {
            this.dom = previous;
            this.addEntry({type: 'runtime', name: 'render.dom', timestamp: Date.now(), context,
                metadata: {component: truncateText(component, MAX_COMPONENT_NAME), operations: counts}});
        };
    }

    /**
     * Returns a bounded copy of the tracer's state. Timestamps are wall-clock
     * milliseconds and durations are performance milliseconds.
     *
     * @returns The snapshot.
     */
    snapshot(): TraceSnapshot {
        return {
            schema: 'piko.debug.trace/2',
            entries: this.getEntries(),
            dropped: this.dropped,
            enabled: this.enabled,
            markers: this.markers.toArray().map(marker => ({...marker})),
            marker_dropped: this.markerDropped,
            sequence: this.sequence,
            clock: 'Date.now timestamps; performance.now durations (simulation clock in some native hosts)'
        };
    }

    /**
     * Records runtime work without console output or application payloads.
     *
     * @param name - The span name.
     * @param duration - The duration in milliseconds.
     * @param detail - Optional short detail.
     * @param context - The context to record; null means the cause is unknown,
     * and leaving it out captures the current context.
     */
    recordSpan(name: string, duration: number, detail?: string, context?: DebugContext | null): void {
        if (!this.enabled) {
            return;
        }
        this.addEntry({
            type: 'runtime',
            name: truncateText(name, MAX_SPAN_NAME),
            duration,
            timestamp: Date.now(),
            context: context === undefined ? this.captureContext() : (context ?? undefined),
            metadata: {detail: detail === undefined ? undefined : truncateText(detail, MAX_SPAN_DETAIL)}
        });
    }

    /**
     * Enables tracing with optional configuration.
     *
     * @param config - Partial configuration to merge with defaults.
     */
    enable(config?: Partial<TraceConfig>): void {
        this.enabled = true;
        traceRuntime.active = traceInspectionHandle;
        if (config) {
            this.config = {...this.config, ...config};
        }
        console.log('%c[Piko] Tracing enabled', 'color: #29e; font-weight: bold', this.config);
    }

    /** Disables tracing. A disable while an inspection holds the tracer is ignored. */
    disable(): void {
        if (this.inspectionHeld) {
            return;
        }
        this.enabled = false;
        traceRuntime.active = undefined;
        console.log('%c[Piko] Tracing disabled', 'color: #999');
    }

    /**
     * Enables tracing for an inspection tool and holds it on across the page's own
     * enable/disable lifecycle.
     *
     * @param config - Partial configuration to merge with defaults.
     */
    enableInspection(config?: Partial<TraceConfig>): void {
        this.inspectionHeld = true;
        this.enable(config);
    }

    /** Releases the inspection hold and disables tracing. */
    disableInspection(): void {
        this.inspectionHeld = false;
        this.disable();
    }

    /**
     * Checks if tracing is enabled.
     *
     * @returns True if tracing is currently enabled.
     */
    isEnabled(): boolean {
        return this.enabled;
    }

    /** Clears all trace entries and markers. */
    clear(): void {
        this.entries.clear();
        this.dropped = 0;
        this.markers.clear();
        this.markerDropped = 0;
    }

    /**
     * Returns all trace entries.
     *
     * @returns A copy of the entries, oldest first.
     */
    getEntries(): TraceEntry[] {
        return this.entries.toArray();
    }

    /**
     * Returns aggregated metrics grouped by name.
     *
     * @returns Record mapping names to their aggregated metrics.
     */
    getMetrics(): Record<string, TraceMetrics> {
        const metrics = new Map<string, {count: number; totalDuration: number; maxDuration: number; minDuration: number}>();

        for (const entry of this.entries.unordered()) {
            let m = metrics.get(entry.name);
            if (!m) {
                m = {count: 0, totalDuration: 0, maxDuration: 0, minDuration: Infinity};
                metrics.set(entry.name, m);
            }
            m.count++;
            if (entry.duration !== undefined) {
                m.totalDuration += entry.duration;
                m.maxDuration = Math.max(m.maxDuration, entry.duration);
                m.minDuration = Math.min(m.minDuration, entry.duration);
            }
        }

        return Object.fromEntries(
            Array.from(metrics.entries()).map(([name, m]) => [
                name,
                {
                    count: m.count,
                    avgDuration: m.count > 0 ? m.totalDuration / m.count : 0,
                    maxDuration: m.maxDuration,
                    minDuration: m.minDuration === Infinity ? 0 : m.minDuration
                }
            ])
        );
    }

    /**
     * Adds a trace entry, overwriting the oldest entry when the buffer is full.
     *
     * @param entry - Trace entry to add.
     */
    private addEntry(entry: TraceEntry): void {
        entry.name = truncateText(entry.name, MAX_SPAN_NAME);
        entry.metadata = boundedMetadata(entry.metadata) as Record<string, unknown> | undefined;
        if (!Object.prototype.hasOwnProperty.call(entry, 'context')) {
            entry.context = this.captureContext();
        }
        if (this.entries.push(entry)) {
            this.dropped++;
        }
    }

    /**
     * Traces a partial reload.
     *
     * @param name - Partial name.
     * @param duration - Duration in milliseconds.
     * @param args - Optional metadata.
     */
    tracePartialReload(name: string, duration: number, args?: Record<string, unknown>): void {
        if (!this.enabled || !this.config.partialReloads) {
            return;
        }

        this.addEntry({
            type: 'partial',
            name,
            duration,
            timestamp: Date.now(),
            metadata: args
        });

        console.log(
            `%c[Piko] Partial Reload: "${name}" (${duration.toFixed(1)}ms)`,
            'color: #29e; font-weight: bold',
            args ? `\n  Args: ${JSON.stringify(boundedMetadata(args))}` : ''
        );
    }

    /**
     * Traces an event emission.
     *
     * @param eventName - Event name.
     * @param source - Source of the event.
     * @param payload - Optional event payload.
     */
    traceEvent(eventName: string, source: string, payload?: unknown): void {
        if (!this.enabled || !this.config.events) {
            return;
        }

        this.addEntry({
            type: 'event',
            name: eventName,
            timestamp: Date.now(),
            metadata: {source, payload}
        });

        console.log(
            `%c[Piko] Event: "${eventName}"`,
            'color: #4a4; font-weight: bold',
            `\n  Source: ${source}`,
            payload !== undefined ? `\n  Payload: ${JSON.stringify(boundedMetadata(payload))}` : ''
        );
    }

    /**
     * Traces a handler execution.
     *
     * @param handlerName - Handler name.
     * @param duration - Duration in milliseconds.
     * @param result - Optional result value.
     */
    traceHandler(handlerName: string, duration: number, result?: unknown): void {
        if (!this.enabled || !this.config.handlers) {
            return;
        }

        this.addEntry({
            type: 'handler',
            name: handlerName,
            duration,
            timestamp: Date.now(),
            metadata: result !== undefined ? {result} : undefined
        });

        console.log(
            `%c[Piko] Handler: "${handlerName}" (${duration.toFixed(1)}ms)`,
            'color: #a4a; font-weight: bold'
        );
    }

    /**
     * Traces an SSE connection event.
     *
     * @param url - SSE endpoint URL.
     * @param event - Connection event type.
     * @param data - Optional event data.
     */
    traceSSE(url: string, event: 'connect' | 'disconnect' | 'message' | 'error', data?: unknown): void {
        if (!this.enabled || !this.config.sse) {
            return;
        }

        this.addEntry({
            type: 'sse',
            name: url,
            timestamp: Date.now(),
            metadata: {event, data}
        });

        const colours: Record<string, string> = {
            connect: 'color: #4a4',
            disconnect: 'color: #a44',
            message: 'color: #29e',
            error: 'color: #f44'
        };

        console.log(
            `%c[Piko] SSE ${event}: "${url}"`,
            `${colours[event]}; font-weight: bold`,
            data !== undefined ? `\n  Data: ${JSON.stringify(boundedMetadata(data))}` : ''
        );
    }
}

/**
 * Builds the handle published on the global debug symbol. Tools outside the
 * page can read and drive the tracer through it. Turning tracing on through the
 * handle takes the inspection hold, with or without the dev widget on the page.
 *
 * @param tracer - The tracer to expose.
 * @returns The inspection handle.
 */
function createInspectionHandle(tracer: PKTracer): TraceInspectionHandle {
    return {
        hookVersion: 1,
        isEnabled: () => tracer.isEnabled(),
        enable: (config?: Partial<TraceConfig>) => {
            // The inspection host owns this handle. The dev-widget gate guards the page's
            // own tools, not the host's opt-in inspection: a page that defines the widget
            // without an instance cannot satisfy it, and the host's inert element is removed
            // by the application's boot before the enable can see it. The host's inspection
            // is the trusted caller of this global, so the hold is taken directly.
            tracer.enableInspection(config);
        },
        disable: () => tracer.disableInspection(),
        clear: () => tracer.clear(),
        snapshot: () => tracer.snapshot(),
        recordSpan: (name, duration, detail, context) => tracer.recordSpan(name, duration, detail, context),
        captureContext: () => tracer.captureContext(),
        withContext: (context, callback) => tracer.withContext(context, callback),
        mark: (name, detail) => tracer.mark(name, detail),
        countDOM: (kind, count) => tracer.countDOM(kind, count),
        beginDOM: component => tracer.beginDOM(component)
    };
}

/** Global tracer instance. */
export const trace = new PKTracer();

/** The tracer as seen by components, core, the dev widget and external tools. */
const traceInspectionHandle = createInspectionHandle(trace);
Object.defineProperty(globalThis, TRACE_KEY, {value: traceInspectionHandle, configurable: true});

/**
 * Logs a trace entry via the global tracer.
 *
 * Only logs if tracing is enabled.
 *
 * @param name - Entry name.
 * @param data - Optional data payload.
 */
export function traceLog(name: string, data?: unknown): void {
    if (!trace.isEnabled()) {
        return;
    }
    trace.traceEvent(name, 'manual', data);
}

/**
 * Creates a traced version of a function.
 *
 * Measures execution time and logs via the tracer.
 *
 * @param name - Name for the trace entry.
 * @param operation - Async function to trace.
 * @returns Wrapped function that traces execution.
 */
export function traceAsync<T>(
    name: string,
    operation: () => Promise<T>
): () => Promise<T> {
    return async () => {
        const start = performance.now();
        try {
            return await operation();
        } finally {
            const duration = performance.now() - start;
            trace.traceHandler(name, duration);
        }
    };
}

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

import {describe, it, expect, beforeEach, afterEach, vi} from 'vitest';
import {trace} from './trace';
import type {DebugContext} from '../../../shared/utils/debugTrace';
import {
    debugBind,
    debugContext,
    debugMark,
    debugRequest,
    debugRun,
    debugSpan,
    truncateText
} from '../../../shared/utils/debugTrace';

const HOST_CONTEXT_KEY = Symbol.for('piko.debug.context');

/** The global object viewed as a symbol-keyed record, so tests can set the host context. */
const globalRecord = globalThis as unknown as Record<symbol, unknown>;

function setHostContext(context: DebugContext): void {
    globalRecord[HOST_CONTEXT_KEY] = context;
}

function clearHostContext(): void {
    delete globalRecord[HOST_CONTEXT_KEY];
}

describe('debug adapter', () => {
    beforeEach(() => {
        vi.spyOn(console, 'log').mockImplementation(() => {});
        trace.clear();
        trace.enable();
    });

    afterEach(() => {
        trace.disable();
        clearHostContext();
        vi.restoreAllMocks();
    });

    it('bounds marker retention and never reuses a sequence after clear', () => {
        for (let index = 0; index < 260; index++) {
            trace.mark('ready');
        }

        const first = trace.snapshot();
        expect(first.markers).toHaveLength(256);
        expect(first.marker_dropped).toBe(4);
        expect(first.markers[0].sequence).toBe(first.sequence - 255);

        trace.clear();
        trace.mark('ready');

        expect(trace.snapshot().markers[0].sequence).toBeGreaterThan(first.sequence);
    });

    it('keeps a scheduling cause on a bound callback after the host context changes', async () => {
        setHostContext({input_id: 17});
        const callback = debugBind(() => debugMark('render'));
        clearHostContext();

        await Promise.resolve();
        callback();
        debugMark('unrelated');

        const entries = trace.getEntries();
        expect(entries[0].context?.input_id).toBe(17);
        expect(entries[1].context).toBeUndefined();
    });

    it('does not leak a context into later asynchronous tasks', async () => {
        const promise = debugRun({input_id: 23}, async () => {
            await Promise.resolve();
            expect(debugContext()).toBeUndefined();
        });

        expect(debugContext()).toBeUndefined();
        await promise;
    });

    it('records a span with no context when none was set at its start', () => {
        const end = debugSpan('work');
        setHostContext({input_id: 5});
        end?.();

        const span = trace.getEntries().find(entry => entry.name === 'work');
        expect(span).toBeDefined();
        expect(span?.context).toBeUndefined();
    });

    it('preserves an existing traceparent and correlates the request span', () => {
        setHostContext({session: 'test', input_id: 9});
        const original = {traceparent: 'existing'};

        const headers = new Headers(debugRequest('/action', original));

        expect(headers.get('traceparent')).toBe('existing');
        expect(headers.get('X-Piko-Debug-Correlation')).toContain('test');
        const requestSpan = trace.getEntries().find(entry => entry.name === 'request.initiated');
        expect(requestSpan?.context?.request_id).toBe(headers.get('X-Piko-Debug-Correlation'));
    });

    it('leaves the headers of a foreign request unchanged', () => {
        setHostContext({session: 'test', input_id: 9});
        const original = {traceparent: 'existing'};

        expect(debugRequest('https://other.invalid/action', original)).toBe(original);
    });

    it('adds a traceparent only when the host supplied valid identifiers', () => {
        setHostContext({trace_id: 'a'.repeat(32), span_id: 'b'.repeat(16)});
        const headers = new Headers(debugRequest('/action', undefined));
        expect(headers.get('traceparent')).toBe(`00-${'a'.repeat(32)}-${'b'.repeat(16)}-01`);

        setHostContext({trace_id: 'not-hex', span_id: 'b'.repeat(16)});
        expect(new Headers(debugRequest('/action', undefined)).has('traceparent')).toBe(false);
    });

    it('builds a valid header value from host strings with control or non-Latin characters', () => {
        setHostContext({session: 'Café-日本', operation: 'line\nbreak'});

        const headers = new Headers(debugRequest('/action', undefined));

        const correlation = headers.get('X-Piko-Debug-Correlation');
        expect(correlation).toMatch(/^[A-Za-z0-9._:-]+$/);
        expect(correlation).toContain('line_break');
    });

    it('sanitises a host-supplied request identifier', () => {
        setHostContext({request_id: 'abc\r\ndef'});

        const headers = new Headers(debugRequest('/action', undefined));

        expect(headers.get('X-Piko-Debug-Correlation')).toBe('abc__def');
    });

    it('returns the original headers when they cannot be copied', () => {
        setHostContext({session: 'test'});
        const invalid = {'bad header': 'value'};

        expect(debugRequest('/action', invalid)).toBe(invalid);
    });

    it('does no clock or callback allocation when disabled', () => {
        trace.disable();
        const clock = vi.spyOn(performance, 'now');
        const callback = (): number => 4;

        expect(debugBind(callback)).toBe(callback);
        expect(debugSpan('x')).toBeUndefined();
        expect(clock).not.toHaveBeenCalled();
    });

    it('captures DOM operation counts and never serialises getters or toJSON', () => {
        const getter = vi.fn(() => 99);
        const toJSON = vi.fn(() => null);
        const payload = {
            get secret(): number {
                return getter();
            },
            toJSON
        };

        trace.traceEvent('payload', 'test', payload);
        const end = trace.beginDOM('pk-graph');
        trace.countDOM('setAttribute', 2);
        end?.();

        expect(getter).not.toHaveBeenCalled();
        expect(toJSON).not.toHaveBeenCalled();
        const domEntry = trace.getEntries().find(entry => entry.name === 'render.dom');
        expect(domEntry?.metadata?.operations).toEqual({setAttribute: 2});
    });
});

describe('truncateText', () => {
    it('returns a short string unchanged', () => {
        expect(truncateText('abc', 5)).toBe('abc');
    });

    it('cuts a long string to the limit', () => {
        expect(truncateText('abcdef', 4)).toBe('abcd');
    });

    it('never splits a surrogate pair', () => {
        const value = `ab\u{1F600}cd`;

        expect(truncateText(value, 3)).toBe('ab');
        expect(truncateText(value, 4)).toBe(`ab\u{1F600}`);
    });

    it('returns an empty string for a zero limit', () => {
        expect(truncateText('abc', 0)).toBe('');
    });
});

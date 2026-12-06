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

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
    BASE_DELAY_MS,
    installDevReload,
    isRouteAffected,
    MAX_RECONNECTS,
    previewSourcePath,
    SSE_URL,
    type DevReload,
    type DevReloadPiko,
} from './devReload';

class FakeEventSource extends EventTarget {
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    closed = false;

    constructor(readonly url: string) {
        super();
    }

    close(): void {
        this.closed = true;
    }

    send(type: string, data: string): void {
        this.dispatchEvent(new MessageEvent(type, { data }));
    }
}

interface Harness {
    piko: DevReloadPiko;
    navigate: ReturnType<typeof vi.fn>;
    sources: FakeEventSource[];
    emitHook(event: 'form:dirty' | 'form:clean'): void;
}

function createHarness(): Harness {
    const hookCallbacks = new Map<string, () => void>();
    const navigate = vi.fn(async () => undefined);
    const sources: FakeEventSource[] = [];
    return {
        navigate,
        sources,
        piko: {
            hooks: {
                on: (event, callback) => {
                    hookCallbacks.set(event, callback);
                    return () => hookCallbacks.delete(event);
                },
            },
            nav: { navigate },
        },
        emitHook: (event) => hookCallbacks.get(event)?.(),
    };
}

function install(harness: Harness): DevReload {
    return installDevReload(harness.piko, (url) => {
        const source = new FakeEventSource(url);
        harness.sources.push(source);
        return source as unknown as EventSource;
    });
}

describe('isRouteAffected', () => {
    it('treats an empty list and the wildcard as every route', () => {
        expect(isRouteAffected('/blog', [])).toBe(true);
        expect(isRouteAffected('/blog', ['*'])).toBe(true);
    });

    it('matches a route and the pages beneath it', () => {
        expect(isRouteAffected('/blog', ['/blog'])).toBe(true);
        expect(isRouteAffected('/blog/post', ['/blog'])).toBe(true);
        expect(isRouteAffected('/blogroll', ['/blog'])).toBe(false);
    });
});

describe('previewSourcePath', () => {
    it.each([
        ['/_piko/dev/preview/email/welcome', 'emails/welcome.pk'],
        ['/_piko/dev/preview/pdf/invoice/render', 'pdfs/invoice.pk'],
        ['/_piko/dev/preview/partial/cards/list', 'partials/cards/list.pk'],
    ])('maps %s to %s', (path, source) => {
        expect(previewSourcePath(path)).toBe(source);
    });

    it.each(['/blog', '/_piko/dev/preview/email', '/_piko/dev/preview/video/intro'])('returns null for %s', (path) => {
        expect(previewSourcePath(path)).toBeNull();
    });
});

describe('installDevReload', () => {
    let harness: Harness;
    let reload: DevReload | null = null;

    beforeEach(() => {
        vi.useFakeTimers();
        vi.spyOn(console, 'debug').mockImplementation(() => {});
        harness = createHarness();
    });

    afterEach(() => {
        reload?.destroy();
        reload = null;
        vi.useRealTimers();
        vi.restoreAllMocks();
        window.history.replaceState(null, '', '/');
    });

    it('connects to the dev event stream', () => {
        reload = install(harness);

        expect(harness.sources).toHaveLength(1);
        expect(harness.sources[0].url).toBe(SSE_URL);
    });

    it('soft-refreshes the page after a rebuild that touches it', () => {
        window.history.replaceState(null, '', '/blog/post');
        reload = install(harness);

        harness.sources[0].send('rebuild-complete', JSON.stringify({ affectedRoutes: ['/blog'] }));

        expect(harness.navigate).toHaveBeenCalledWith(window.location.href, { replace: true, scroll: false });
    });

    it('ignores a rebuild of other routes', () => {
        window.history.replaceState(null, '', '/about');
        reload = install(harness);

        harness.sources[0].send('rebuild-complete', JSON.stringify({ affectedRoutes: ['/blog'] }));

        expect(harness.navigate).not.toHaveBeenCalled();
    });

    it('skips the refresh while a form has unsaved changes', () => {
        reload = install(harness);

        harness.emitHook('form:dirty');
        harness.sources[0].send('rebuild-complete', JSON.stringify({ affectedRoutes: ['*'] }));
        expect(harness.navigate).not.toHaveBeenCalled();

        harness.emitHook('form:clean');
        harness.sources[0].send('rebuild-complete', JSON.stringify({ affectedRoutes: ['*'] }));
        expect(harness.navigate).toHaveBeenCalledTimes(1);
    });

    it('reports a failed soft refresh', async () => {
        const error = vi.spyOn(console, 'error').mockImplementation(() => {});
        harness.navigate.mockRejectedValueOnce(new Error('offline'));
        reload = install(harness);

        harness.sources[0].send('rebuild-complete', JSON.stringify({ affectedRoutes: ['*'] }));
        await vi.waitFor(() => expect(error).toHaveBeenCalledTimes(1));
    });

    it('ignores an event with invalid JSON', () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        reload = install(harness);

        harness.sources[0].send('rebuild-complete', '{');
        harness.sources[0].send('template-changed', '{');

        expect(harness.navigate).not.toHaveBeenCalled();
        expect(warn).toHaveBeenCalledTimes(2);
    });

    it('reloads the embedded document of a PDF preview whose template changed', () => {
        window.history.replaceState(null, '', '/_piko/dev/preview/pdf/invoice/render');
        const embed = document.createElement('embed');
        embed.type = 'application/pdf';
        embed.src = 'http://localhost/_piko/dev/preview/pdf/invoice/file';
        document.body.appendChild(embed);
        reload = install(harness);

        harness.sources[0].send('template-changed', JSON.stringify({ affectedPaths: ['pdfs/invoice.pk'] }));

        expect(new URL(embed.src).searchParams.has('_t')).toBe(true);
        embed.remove();
    });

    it('leaves a preview alone when another template changed', () => {
        window.history.replaceState(null, '', '/_piko/dev/preview/pdf/invoice/render');
        const embed = document.createElement('embed');
        embed.type = 'application/pdf';
        embed.src = 'http://localhost/_piko/dev/preview/pdf/invoice/file';
        document.body.appendChild(embed);
        reload = install(harness);

        harness.sources[0].send('template-changed', JSON.stringify({ affectedPaths: ['pdfs/receipt.pk'] }));

        expect(new URL(embed.src).searchParams.has('_t')).toBe(false);
        embed.remove();
    });

    it('reconnects with a growing delay and stops after the limit', () => {
        reload = install(harness);

        for (let attempt = 1; attempt <= MAX_RECONNECTS; attempt++) {
            const current = harness.sources[harness.sources.length - 1];
            current.onerror?.();
            expect(current.closed).toBe(true);
            vi.advanceTimersByTime(BASE_DELAY_MS * Math.min(attempt, 5));
        }
        expect(harness.sources).toHaveLength(MAX_RECONNECTS + 1);

        harness.sources[harness.sources.length - 1].onerror?.();
        vi.advanceTimersByTime(BASE_DELAY_MS * 10);
        expect(harness.sources).toHaveLength(MAX_RECONNECTS + 1);
    });

    it('resets the reconnect count once the stream opens', () => {
        reload = install(harness);

        harness.sources[0].onerror?.();
        vi.advanceTimersByTime(BASE_DELAY_MS);
        harness.sources[1].onopen?.();
        harness.sources[1].onerror?.();
        vi.advanceTimersByTime(BASE_DELAY_MS);

        expect(harness.sources).toHaveLength(3);
    });

    it('closes the stream and cancels a pending reconnect on destroy', () => {
        reload = install(harness);
        harness.sources[0].onerror?.();

        reload.destroy();
        reload = null;
        vi.advanceTimersByTime(BASE_DELAY_MS * 10);

        expect(harness.sources).toHaveLength(1);
    });

    it('closes an open stream on destroy', () => {
        reload = install(harness);

        reload.destroy();
        reload = null;

        expect(harness.sources[0].closed).toBe(true);
    });
});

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
import {createRouter, type Router, type RouterDependencies} from '@/core/Router';
import type {FetchClient, FetchResult} from '@/core/FetchClient';
import {createRuntimeVersionGate} from '@/core/RuntimeVersion';
import {browserWindowOperations} from '@/core/BrowserAPIs';
import {
    beginRemoteRender,
    createPartialHistoryRestorer,
    readPartialHistoryRecords,
    remoteRenderKey,
    settleRemoteRender,
    restoredArgs,
    writePartialHistory,
    MAX_HISTORY_ARGS,
    MAX_HISTORY_URL_LENGTH,
    MAX_HISTORY_VALUE_LENGTH,
    PARTIAL_HISTORY_STATE_KEY,
    type PartialHistoryRecord
} from '@/core/partialHistory';
import {reloadPartial} from '@/pk/coordination';

const PAGE_PATH = '/paper_stocks';

const PARTIAL_SRC = '/_piko/partial/stocks';

function waitForPopState(): Promise<void> {
    return new Promise(resolve => {
        window.addEventListener('popstate', () => resolve(), {once: true});
    });
}

async function settle(): Promise<void> {
    for (let i = 0; i < 5; i++) {
        await new Promise(resolve => setTimeout(resolve, 0));
    }
}

async function goBack(): Promise<void> {
    const popped = waitForPopState();
    history.back();
    await popped;
    await settle();
}

async function goForward(): Promise<void> {
    const popped = waitForPopState();
    history.forward();
    await popped;
    await settle();
}

function stocksPartial(): HTMLElement {
    return document.querySelector('[partial_name="stocks"]') as HTMLElement;
}

function mountStocksPartial(): void {
    document.body.innerHTML = `<div id="app"><div partial="p1" partial_name="stocks" partial_src="${PARTIAL_SRC}" partial_props=""><p class="label">Page 1</p></div></div>`;
}

function partialResponse(url: string): Response {
    const parsed = new URL(url, window.location.origin);
    if (parsed.pathname === NEWS_SRC) {
        const issue = parsed.searchParams.get('n') ?? '1';
        return new Response(`<div partial="p2" partial_name="news"><p class="label">News ${issue}</p></div>`, {status: 200});
    }
    const page = parsed.searchParams.get('page') ?? '1';
    return new Response(`<div partial="p1" partial_name="stocks"><p class="label">Page ${page}</p></div>`, {status: 200});
}

const NEWS_SRC = '/_piko/partial/news';

function mountNewsPartial(): void {
    document.getElementById('app')?.insertAdjacentHTML('beforeend', `<div partial="p2" partial_name="news" partial_src="${NEWS_SRC}" partial_props=""><p class="label">News 1</p></div>`);
}

function newsPartial(): HTMLElement {
    return document.querySelector('[partial_name="news"]') as HTMLElement;
}

async function goBackBy(steps: number): Promise<void> {
    const popped = waitForPopState();
    history.go(-steps);
    await popped;
    await settle();
}

function createMockFetchClient(): FetchClient {
    return {
        get: vi.fn(async (): Promise<FetchResult> => [true, '<html><head><title>Next</title></head><body><div id="app">next</div></body></html>']),
        post: vi.fn(async () => new Response('ok')),
        abort: vi.fn(),
        getController: vi.fn(() => null)
    };
}

function createTestRouter(fetchClient: FetchClient, onPageLoad: RouterDependencies['onPageLoad']): Router {
    return createRouter({
        fetchClient,
        loader: {show: vi.fn(), hide: vi.fn(), setProgress: vi.fn(), headersReceived: vi.fn(), destroy: vi.fn()},
        errorDisplay: {show: vi.fn(), clear: vi.fn()},
        onPageLoad,
        windowOps: browserWindowOperations,
        runtimeVersionGate: createRuntimeVersionGate({ownVersion: null})
    });
}

function partialFetchUrls(fetchMock: ReturnType<typeof vi.fn>): string[] {
    return fetchMock.mock.calls.map(call => String(call[0]));
}

describe('partial reload history', () => {
    let fetchMock: ReturnType<typeof vi.fn>;
    let fetchClient: FetchClient;
    let onPageLoad: ReturnType<typeof vi.fn<RouterDependencies['onPageLoad']>>;
    let router: Router;
    let originalFetch: typeof fetch;

    beforeEach(() => {
        history.replaceState(null, '', PAGE_PATH);
        mountStocksPartial();
        originalFetch = global.fetch;
        fetchMock = vi.fn(async (url: string) => partialResponse(url));
        global.fetch = fetchMock as unknown as typeof fetch;
        fetchClient = createMockFetchClient();
        onPageLoad = vi.fn<RouterDependencies['onPageLoad']>();
        router = createTestRouter(fetchClient, onPageLoad);
    });

    afterEach(() => {
        router.destroy();
        global.fetch = originalFetch;
        document.body.innerHTML = '';
        vi.restoreAllMocks();
    });

    describe('push', () => {
        it('should write the args into the query string and add a history entry', async () => {
            const lengthBefore = history.length;

            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});

            expect(window.location.pathname).toBe(PAGE_PATH);
            expect(window.location.search).toBe('?page=2');
            expect(history.length).toBe(lengthBefore + 1);
            expect(stocksPartial().textContent).toBe('Page 2');
            expect(readPartialHistoryRecords(history.state)).toEqual([{name: 'stocks', keys: ['page'], initial: ''}]);
        });

        it('should keep query parameters the partial does not own', async () => {
            history.replaceState(null, '', `${PAGE_PATH}?filter=matte`);

            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});

            const query = new URLSearchParams(window.location.search);
            expect(query.get('filter')).toBe('matte');
            expect(query.get('page')).toBe('2');
        });

        it('should drop parameters the partial wrote before but no longer passes', async () => {
            await reloadPartial('stocks', {args: {page: 2, sort: 'name'}, history: 'push'});
            await reloadPartial('stocks', {args: {page: 3}, history: 'push'});

            expect(window.location.search).toBe('?page=3');
        });

        it('should mark the entry it leaves with the partial baseline', async () => {
            stocksPartial().setAttribute('partial_props', 'category=card');

            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await goBack();

            expect(readPartialHistoryRecords(history.state)).toEqual([{name: 'stocks', keys: ['page'], baseline: 'category=card'}]);
            expect(partialFetchUrls(fetchMock).at(-1)).toContain('category=card');
        });

        it('should carry the arguments from before the first write to later entries', async () => {
            stocksPartial().setAttribute('partial_props', 'category=card');

            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await reloadPartial('stocks', {args: {page: 3}, history: 'push'});

            expect(readPartialHistoryRecords(history.state)).toEqual([{name: 'stocks', keys: ['page'], initial: 'category=card'}]);
        });

        it('should not touch the URL when history is omitted', async () => {
            const lengthBefore = history.length;

            await reloadPartial('stocks', {args: {page: 2}});

            expect(window.location.search).toBe('');
            expect(history.length).toBe(lengthBefore);
        });
    });

    describe('replace', () => {
        it('should rewrite the current entry without adding one', async () => {
            const lengthBefore = history.length;

            await reloadPartial('stocks', {args: {page: 2}, history: 'replace'});

            expect(window.location.search).toBe('?page=2');
            expect(history.length).toBe(lengthBefore);
            expect(readPartialHistoryRecords(history.state)).toEqual([{name: 'stocks', keys: ['page'], initial: ''}]);
        });
    });

    describe('Back and Forward', () => {
        it('should re-render the partial with args from the URL instead of navigating', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await reloadPartial('stocks', {args: {page: 3}, history: 'push'});
            expect(stocksPartial().textContent).toBe('Page 3');

            await goBack();
            expect(window.location.search).toBe('?page=2');
            expect(stocksPartial().textContent).toBe('Page 2');

            await goBack();
            expect(window.location.search).toBe('');
            expect(stocksPartial().textContent).toBe('Page 1');

            await goForward();
            expect(window.location.search).toBe('?page=2');
            expect(stocksPartial().textContent).toBe('Page 2');

            expect(fetchClient.get).not.toHaveBeenCalled();
            expect(onPageLoad).not.toHaveBeenCalled();
        });

        it('should not write history while restoring', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            const lengthAfterPush = history.length;

            await goBack();

            expect(history.length).toBe(lengthAfterPush);
            expect(window.location.search).toBe('');
        });

        it('should skip the request when the partial already shows the restored args', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'replace'});
            history.pushState({scrollY: 0, [PARTIAL_HISTORY_STATE_KEY]: [{name: 'stocks', keys: ['page']}]}, '', `${PAGE_PATH}?page=2&other=1`);
            history.pushState(null, '', `${PAGE_PATH}?page=2&other=2`);
            const callsBefore = fetchMock.mock.calls.length;

            await goBack();

            expect(fetchMock.mock.calls.length).toBe(callsBefore);
        });

        it('should navigate when a recorded partial is no longer on the page', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await reloadPartial('stocks', {args: {page: 3}, history: 'push'});
            document.body.innerHTML = '';

            await goBack();

            expect(fetchClient.get).toHaveBeenCalledTimes(1);
            expect(vi.mocked(fetchClient.get).mock.calls[0][0]).toContain('page=2');
        });

        it('should load the full page when the re-render fails', async () => {
            const reload = vi.fn();
            router.destroy();
            router = createTestRouter(fetchClient, onPageLoad);
            vi.spyOn(browserWindowOperations, 'locationReload').mockImplementation(reload);
            vi.spyOn(console, 'error').mockImplementation(() => undefined);
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            fetchMock.mockImplementation(async () => new Response('boom', {status: 500}));

            await goBack();

            expect(reload).toHaveBeenCalledTimes(1);
        });
    });

    describe('restoring', () => {
        it('should reload a partial that shows the restored args while a newer reload is in flight', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            let releaseReload: (response: Response) => void = () => undefined;
            fetchMock.mockImplementationOnce(() => new Promise<Response>(resolve => {
                releaseReload = resolve;
            }));
            const inFlight = reloadPartial('stocks', {args: {page: 5}});
            const restore = createPartialHistoryRestorer();
            const record: PartialHistoryRecord = {name: 'stocks', keys: ['page']};
            stocksPartial().setAttribute('partial_props', 'page=2');

            await restore([record], new URL(`http://localhost${PAGE_PATH}?page=2`) as unknown as Location);
            releaseReload(partialResponse(`${PARTIAL_SRC}?page=5`));
            await inFlight;

            expect(partialFetchUrls(fetchMock).at(-1)).toContain('page=2');
            expect(stocksPartial().textContent).toBe('Page 2');
        });

        it('should reset a partial the target entry does not track when Back skips several entries', async () => {
            mountNewsPartial();
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await reloadPartial('news', {args: {n: 4}, history: 'push'});
            expect(newsPartial().textContent).toBe('News 4');

            await goBackBy(2);

            expect(window.location.search).toBe('');
            expect(stocksPartial().textContent).toBe('Page 1');
            expect(newsPartial().textContent).toBe('News 1');
            expect(fetchClient.get).not.toHaveBeenCalled();
        });
    });

    describe('undoing a failed write', () => {
        beforeEach(() => {
            vi.spyOn(console, 'error').mockImplementation(() => undefined);
        });

        it('should go back to the previous entry when a pushed reload fails', async () => {
            fetchMock.mockImplementation(async () => new Response('boom', {status: 500}));

            const popped = waitForPopState();
            await expect(reloadPartial('stocks', {args: {page: 2}, history: 'push'})).rejects.toThrow();
            await popped;
            await settle();

            expect(window.location.search).toBe('');
            expect(stocksPartial().textContent).toBe('Page 1');
        });

        it('should put the previous URL back when a replacing reload fails', async () => {
            fetchMock.mockImplementation(async () => new Response('boom', {status: 500}));

            await expect(reloadPartial('stocks', {args: {page: 2}, history: 'replace'})).rejects.toThrow();

            expect(window.location.search).toBe('');
            expect(readPartialHistoryRecords(history.state)).toEqual([]);
        });
    });

    describe('interaction with SPA navigation', () => {
        it('should keep partial records on the entry a link navigation leaves', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});

            await router.navigateTo('/other');
            expect(window.location.pathname).toBe('/other');
            expect(onPageLoad).toHaveBeenCalledTimes(1);

            await goBack();
            expect(window.location.search).toBe('?page=2');
            expect(readPartialHistoryRecords(history.state)).toEqual([{name: 'stocks', keys: ['page'], initial: ''}]);
        });

        it('should navigate, not restore in place, when Back crosses to another page', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await router.navigateTo('/other');
            vi.mocked(fetchClient.get).mockClear();

            await goBack();

            expect(fetchClient.get).toHaveBeenCalledTimes(1);
            expect(vi.mocked(fetchClient.get).mock.calls[0][0]).toContain(`${PAGE_PATH}?page=2`);
            expect(onPageLoad).toHaveBeenCalledTimes(2);
        });

        it('should restore in place again once Back has returned to the page', async () => {
            await reloadPartial('stocks', {args: {page: 2}, history: 'push'});
            await router.navigateTo('/other');
            await goBack();
            vi.mocked(fetchClient.get).mockClear();
            onPageLoad.mockClear();

            await goBack();

            expect(window.location.search).toBe('');
            expect(stocksPartial().textContent).toBe('Page 1');
            expect(fetchClient.get).not.toHaveBeenCalled();
            expect(onPageLoad).not.toHaveBeenCalled();
        });

        it('should still navigate on Back between plain SPA entries', async () => {
            await router.navigateTo('/other');
            vi.mocked(fetchClient.get).mockClear();

            await goBack();

            expect(fetchClient.get).toHaveBeenCalledTimes(1);
            expect(vi.mocked(fetchClient.get).mock.calls[0][0]).toContain(PAGE_PATH);
        });
    });

    describe('validation', () => {
        beforeEach(() => {
            vi.spyOn(console, 'warn').mockImplementation(() => undefined);
        });

        it.each([
            ['a reserved framework parameter', {_f: 'x'}],
            ['a name with URL syntax', {'a&b': 'x'}],
            ['an object value', {page: {n: 2}}],
            ['a non-finite number', {page: Number.POSITIVE_INFINITY}],
            ['an over-long value', {q: 'x'.repeat(MAX_HISTORY_VALUE_LENGTH + 1)}],
            ['too many arguments', Object.fromEntries(Array.from({length: MAX_HISTORY_ARGS + 1}, (_, i) => [`k${i}`, i]))]
        ])('should skip the history write but still reload for %s', async (_label, args) => {
            const lengthBefore = history.length;

            await reloadPartial('stocks', {args, history: 'push'});

            expect(history.length).toBe(lengthBefore);
            expect(window.location.search).toBe('');
            expect(fetchMock).toHaveBeenCalledTimes(1);
            expect(console.warn).toHaveBeenCalled();
        });

        it('should skip the history write when the URL would be too long', () => {
            const args = Object.fromEntries(Array.from({length: 5}, (_, i) => [`k${i}`, 'x'.repeat(MAX_HISTORY_VALUE_LENGTH)]));

            const written = writePartialHistory({mode: 'push', name: 'stocks', args});

            expect(written).toBeNull();
            expect(window.location.href.length).toBeLessThan(MAX_HISTORY_URL_LENGTH);
        });

        it('should skip the history write for a partial with no partial_name', async () => {
            const element = stocksPartial();
            element.removeAttribute('partial_name');

            await reloadPartial(element, {args: {page: 2}, history: 'push'});

            expect(window.location.search).toBe('');
        });

        it('should ignore malformed records in history state', () => {
            expect(readPartialHistoryRecords({[PARTIAL_HISTORY_STATE_KEY]: [{name: 'stocks', keys: ['_f']}]})).toEqual([]);
            expect(readPartialHistoryRecords({[PARTIAL_HISTORY_STATE_KEY]: [{name: 'stocks', keys: 'page'}]})).toEqual([]);
            expect(readPartialHistoryRecords({[PARTIAL_HISTORY_STATE_KEY]: [{name: '', keys: []}]})).toEqual([]);
            expect(readPartialHistoryRecords({[PARTIAL_HISTORY_STATE_KEY]: [{name: 'r', keys: [], remote: {src: '//evil.example/x', by: 'id'}}]})).toEqual([]);
            expect(readPartialHistoryRecords({[PARTIAL_HISTORY_STATE_KEY]: 'nope'})).toEqual([]);
            expect(readPartialHistoryRecords(null)).toEqual([]);
        });

        it('should navigate normally when Back reaches an entry with malformed records', async () => {
            history.replaceState({scrollY: 0, [PARTIAL_HISTORY_STATE_KEY]: [{name: 'stocks', keys: ['_f']}]}, '', PAGE_PATH);
            history.pushState(null, '', `${PAGE_PATH}?page=9`);

            await goBack();

            expect(fetchClient.get).toHaveBeenCalledTimes(1);
        });
    });

    describe('restoredArgs', () => {
        it('should overlay owned URL parameters on the baseline', () => {
            const record: PartialHistoryRecord = {name: 'stocks', keys: ['page'], baseline: 'category=card&page=1'};
            const location = new URL('http://localhost/paper_stocks?page=4&unrelated=1') as unknown as Location;

            expect(restoredArgs(record, location)).toEqual({category: 'card', page: '4'});
        });
    });

    describe('remote renders', () => {
        it('should restore a remote render entry through the remote renderer', async () => {
            document.body.innerHTML = '<div id="results">old</div>';
            const remoteRender = vi.fn(async () => true);
            const restore = createPartialHistoryRestorer(remoteRender);
            const record: PartialHistoryRecord = {name: 'results', keys: ['q'], remote: {src: '/search?_f=1', by: 'id', patchMethod: 'morph'}};
            const location = new URL('http://localhost/page?q=shoes') as unknown as Location;

            const pending = restore([record], location);
            await pending;

            expect(pending).not.toBeNull();
            expect(remoteRender).toHaveBeenCalledWith(expect.objectContaining({
                src: '/search?_f=1',
                args: {q: 'shoes'},
                patchLocation: document.getElementById('results'),
                patchMethod: 'morph'
            }));
        });

        it('should skip a remote render entry whose target already shows the restored args', async () => {
            document.body.innerHTML = '<div id="results">shoes</div>';
            const target = document.getElementById('results') as HTMLElement;
            settleRemoteRender(target, remoteRenderKey('/search', {q: 'shoes'}));
            const remoteRender = vi.fn(async () => true);
            const restore = createPartialHistoryRestorer(remoteRender);
            const record: PartialHistoryRecord = {name: 'results', keys: ['q'], remote: {src: '/search', by: 'id'}};

            await restore([record], new URL('http://localhost/page?q=shoes') as unknown as Location);

            expect(remoteRender).not.toHaveBeenCalled();
        });

        it('should render a remote target again while a render of it is in flight', async () => {
            document.body.innerHTML = '<div id="results">shoes</div>';
            const target = document.getElementById('results') as HTMLElement;
            settleRemoteRender(target, remoteRenderKey('/search', {q: 'shoes'}));
            beginRemoteRender(target);
            const remoteRender = vi.fn(async () => true);
            const restore = createPartialHistoryRestorer(remoteRender);
            const record: PartialHistoryRecord = {name: 'results', keys: ['q'], remote: {src: '/search', by: 'id'}};

            await restore([record], new URL('http://localhost/page?q=shoes') as unknown as Location);

            expect(remoteRender).toHaveBeenCalledTimes(1);
        });

        it('should reject when the remote render fails, so the router loads the full page', async () => {
            document.body.innerHTML = '<div id="results">old</div>';
            const restore = createPartialHistoryRestorer(vi.fn(async () => false));
            const record: PartialHistoryRecord = {name: 'results', keys: ['q'], remote: {src: '/search', by: 'id'}};

            const pending = restore([record], new URL('http://localhost/page?q=x') as unknown as Location);

            await expect(pending).rejects.toThrow('failed');
        });

        it('should not restore a remote render entry without a remote renderer', () => {
            document.body.innerHTML = '<div id="results">old</div>';
            const restore = createPartialHistoryRestorer();
            const record: PartialHistoryRecord = {name: 'results', keys: ['q'], remote: {src: '/search', by: 'id'}};

            expect(restore([record], new URL('http://localhost/page?q=x') as unknown as Location)).toBeNull();
        });
    });
});

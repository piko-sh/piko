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

/// <reference path="../../../shared/types/index.d.ts" />

/** SSE_URL names the development server's event stream. */
export const SSE_URL = '/_piko/dev/events';

/** MAX_RECONNECTS limits consecutive reconnection attempts. */
export const MAX_RECONNECTS = 30;

/** BASE_DELAY_MS sets the initial reconnection delay in milliseconds. */
export const BASE_DELAY_MS = 500;

/** MAX_DELAY_STEPS caps the reconnection delay in multiples of BASE_DELAY_MS. */
const MAX_DELAY_STEPS = 5;

/** PREVIEW_PREFIX identifies development preview URLs. */
const PREVIEW_PREFIX = '/_piko/dev/preview/';

/** RENDER_SUFFIX identifies a preview's rendered output. */
const RENDER_SUFFIX = '/render';

/** PREVIEW_SOURCE_DIRECTORIES maps preview types to their source directories. */
const PREVIEW_SOURCE_DIRECTORIES: Record<string, string> = {
    email: 'emails/',
    pdf: 'pdfs/',
    page: 'pages/',
    partial: 'partials/',
};

/** RebuildEvent lists the routes affected by a rebuild. */
interface RebuildEvent {
    /**
     * affectedRoutes holds the changed routes. An empty list or "*" includes every route.
     */
    affectedRoutes: string[];
}

/** TemplateChangedEvent identifies templates changed during development. */
interface TemplateChangedEvent {
    /** affectedPaths lists changed source paths, such as "emails/welcome.pk". */
    affectedPaths: string[];
}

/** DevReloadPiko supplies the hooks and navigation used by the development reloader. */
export interface DevReloadPiko {
    /** hooks registers callbacks for changes to form state. */
    readonly hooks: {
        /**
         * on registers a callback for a hook event.
         *
         * @param event - The hook event to listen for.
         * @param callback - Called for each event.
         * @returns A function that removes the callback.
         */
        on(event: 'form:dirty' | 'form:clean', callback: () => void): () => void;
    };
    /** nav refreshes the current page through client-side navigation. */
    readonly nav: {
        /**
         * navigate navigates to a URL.
         *
         * @param url - The URL to navigate to.
         * @param options - Whether to replace the history entry and keep the scroll
         * position.
         * @returns A promise that settles when navigation finishes.
         */
        navigate(url: string, options: {replace: boolean; scroll: boolean}): Promise<void>;
    };
}

/** DevReload controls the development reload connection. */
export interface DevReload {
    /**
     * destroy closes the event stream, cancels any pending reconnect and removes the
     * hooks.
     */
    destroy(): void;
}

/**
 * isRouteAffected reports whether a rebuild touched the page at a path.
 *
 * @param currentPath - The path of the current page.
 * @param affectedRoutes - The routes the rebuild touched, or `["*"]` or an empty list for
 * every route.
 * @returns True when the page should refresh.
 */
export function isRouteAffected(currentPath: string, affectedRoutes: string[]): boolean {
    if (affectedRoutes.length === 0 || affectedRoutes.includes('*')) {
        return true;
    }
    return affectedRoutes.some((route) => currentPath === route || currentPath.startsWith(`${route}/`));
}

/**
 * previewSourcePath resolves a development preview URL to its template source path.
 *
 * @param currentPath - The path of the current page, such as
 * "/_piko/dev/preview/email/welcome/render".
 * @returns The source path, such as "emails/welcome.pk", or null when the page is not a
 * preview of a known component type.
 */
export function previewSourcePath(currentPath: string): string | null {
    if (!currentPath.startsWith(PREVIEW_PREFIX)) {
        return null;
    }
    const rest = currentPath.slice(PREVIEW_PREFIX.length);
    const slashIndex = rest.indexOf('/');
    if (slashIndex === -1) {
        return null;
    }
    const directory = PREVIEW_SOURCE_DIRECTORIES[rest.slice(0, slashIndex)] as string | undefined;
    if (directory === undefined) {
        return null;
    }
    let templatePath = rest.slice(slashIndex + 1);
    if (templatePath.endsWith(RENDER_SUFFIX)) {
        templatePath = templatePath.slice(0, -RENDER_SUFFIX.length);
    }
    return `${directory}${templatePath}.pk`;
}

/**
 * reloadChangedPreview reloads the open preview when its template changed. A PDF preview
 * reloads only its embedded document, and any other preview reloads the page.
 *
 * @param affectedPaths - The source paths that changed, or `["*"]` for all of them.
 */
function reloadChangedPreview(affectedPaths: string[]): void {
    const sourcePath = previewSourcePath(window.location.pathname);
    if (sourcePath === null || !(affectedPaths.includes(sourcePath) || affectedPaths.includes('*'))) {
        return;
    }
    console.debug('[piko/dev] Preview template changed, reloading');

    const embed = document.querySelector<HTMLEmbedElement>('embed[type="application/pdf"]');
    if (embed) {
        const url = new URL(embed.src);
        url.searchParams.set('_t', String(Date.now()));
        embed.src = url.toString();
        return;
    }
    window.location.reload();
}

/**
 * parseEventData parses the JSON payload of a dev event.
 *
 * @param event - The SSE message.
 * @returns The payload, or null after a warning when it is not valid JSON.
 */
function parseEventData<T>(event: MessageEvent): T | null {
    try {
        return JSON.parse(String(event.data)) as T;
    } catch (error) {
        console.warn('[piko/dev] Ignoring a dev event with invalid JSON.', error);
        return null;
    }
}

/**
 * installDevReload connects to the dev event stream and refreshes the page when a rebuild
 * touches it.
 *
 * A rebuild soft-refreshes the current page unless a form on it has unsaved changes, and
 * a template change reloads the open preview of that template. A dropped stream
 * reconnects with a growing delay, up to MAX_RECONNECTS times.
 *
 * @param pk - The Piko namespace.
 * @param createEventSource - Opens the development event stream.
 * @returns A handle that closes the stream and removes the hooks.
 */
export function installDevReload(
    pk: DevReloadPiko,
    createEventSource: (url: string) => EventSource = (url) => new EventSource(url),
): DevReload {
    let eventSource: EventSource | null = null;
    let reconnectCount = 0;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;
    let hasDirtyForm = false;
    const removeHooks = [
        pk.hooks.on('form:dirty', () => { hasDirtyForm = true; }),
        pk.hooks.on('form:clean', () => { hasDirtyForm = false; }),
    ];

    const refreshAfterRebuild = (affectedRoutes: string[]): void => {
        if (!isRouteAffected(window.location.pathname, affectedRoutes)) {
            console.debug('[piko/dev] Rebuild did not affect current page');
            return;
        }
        if (hasDirtyForm) {
            console.debug('[piko/dev] Skipping refresh: dirty form');
            return;
        }
        console.debug('[piko/dev] Soft-refreshing page');
        pk.nav.navigate(window.location.href, {replace: true, scroll: false}).catch((error: unknown) => {
            console.error('[piko/dev] Soft refresh failed.', error);
        });
    };

    const connect = (): void => {
        reconnectTimer = null;
        const source = createEventSource(SSE_URL);
        eventSource = source;
        source.onopen = () => {
            reconnectCount = 0;
            console.debug('[piko/dev] Connected to dev event stream');
        };
        source.addEventListener('rebuild-complete', (event: MessageEvent) => {
            const data = parseEventData<RebuildEvent>(event);
            if (data) {
                refreshAfterRebuild(data.affectedRoutes);
            }
        });
        source.addEventListener('template-changed', (event: MessageEvent) => {
            const data = parseEventData<TemplateChangedEvent>(event);
            if (data) {
                reloadChangedPreview(data.affectedPaths);
            }
        });
        source.onerror = () => {
            source.close();
            eventSource = null;
            if (reconnectCount < MAX_RECONNECTS) {
                reconnectCount++;
                reconnectTimer = setTimeout(connect, BASE_DELAY_MS * Math.min(reconnectCount, MAX_DELAY_STEPS));
            }
        };
    };

    connect();

    return {
        destroy(): void {
            if (reconnectTimer !== null) {
                clearTimeout(reconnectTimer);
                reconnectTimer = null;
            }
            eventSource?.close();
            eventSource = null;
            for (const removeHook of removeHooks.splice(0)) {
                removeHook();
            }
        },
    };
}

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

import {partial, type PartialHandle, type ReloadMode} from './partial';
import {debounce} from './utils';
import {applyLoadingIndicator, removeLoadingIndicator} from './loadingState';
import {reportDiagnostic} from '@/services/DiagnosticReporter';
import {undoPartialHistory, writePartialHistory, type PartialHistoryMode, type PartialHistoryWrite} from '@/core/partialHistory';

/** Base delay in milliseconds for exponential backoff retry. */
const RETRY_BACKOFF_BASE_MS = 1000;

/** Configuration options for reloadPartial(). */
export interface ReloadOptions {
    /** Arguments to pass to the partial endpoint. */
    args?: Record<string, unknown>;
    /** Auto-toggle pk-loading class (default: true). */
    loading?: boolean;
    /** Show optimistic UI before server responds. */
    optimistic?: unknown;
    /** Called on successful reload. */
    onSuccess?: (html: string) => void;
    /** Called on reload error. */
    onError?: (error: Error) => void;
    /** Number of retry attempts (default: 0). */
    retry?: number;
    /**
     * Sets the delay in milliseconds before a reload runs.
     * The most recent call for the same partial supplies the arguments and options.
     */
    debounce?: number;
    /**
     * How the live partial root reconciles with the server response.
     * Defaults to `'merge'` (server attrs overwrite their live counterparts;
     * live-only attrs are preserved). See `ReloadMode` for the alternatives.
     */
    mode?: ReloadMode;
    /**
     * Attributes the server is authoritative for on the partial root.
     * When set, only these attribute names are copied from the server response;
     * everything else on the live root is preserved.
     */
    ownedAttrs?: string[];
    /** Attribute names that must never be modified on the live partial root. */
    preserveAttrs?: string[];
    /**
     * Records `args` in the URL so Back and Forward can reload the partial.
     *
     * Other query parameters are kept. Invalid history arguments produce a warning and
     * the reload still runs. Omit `history` to leave the URL unchanged.
     */
    history?: PartialHistoryMode;
}

/** Configuration options for reloadGroup(). */
export interface ReloadGroupOptions {
    /** Arguments to pass to all partials. */
    args?: Record<string, unknown>;
    /** Execution order across the group. Defaults to `'parallel'`. */
    concurrency?: 'sequential' | 'parallel';
    /** Shares the same args across all partials. */
    shareArgs?: boolean;
    /** Auto-toggle pk-loading class. */
    loading?: boolean;
    /** Progress callback. */
    onProgress?: (completed: number, total: number) => void;
    /**
     * Reconciliation mode forwarded to every reload in the group.
     * See {@link ReloadOptions.mode}.
     */
    mode?: ReloadMode;
    /** Forwarded to every reload in the group. See {@link ReloadOptions.ownedAttrs}. */
    ownedAttrs?: string[];
    /** Forwarded to every reload in the group. See {@link ReloadOptions.preserveAttrs}. */
    preserveAttrs?: string[];
}

/** Configuration options for autoRefresh(). */
export interface AutoRefreshOptions {
    /** Interval between refreshes in milliseconds. */
    interval: number;
    /** Condition function; skips refresh if it returns false. */
    when?: () => boolean;
    /** Error handling: 'retry' (default) or 'stop'. */
    onError?: 'retry' | 'stop';
    /** Maximum retry attempts before stopping (default: 3). */
    maxRetries?: number;
    /** Reconciliation mode forwarded to each refresh. See {@link ReloadOptions.mode}. */
    mode?: ReloadMode;
    /** Forwarded to each refresh. See {@link ReloadOptions.ownedAttrs}. */
    ownedAttrs?: string[];
    /** Forwarded to each refresh. See {@link ReloadOptions.preserveAttrs}. */
    preserveAttrs?: string[];
}

/** Node in a cascade reload tree. */
export interface CascadeNode {
    /** Partial name. */
    name: string;
    /** Child partials to reload after this one. */
    children?: CascadeNode[];
}

/** Configuration options for reloadCascade(). */
export interface CascadeOptions {
    /** Arguments to pass to all partials. */
    args?: Record<string, unknown>;
    /** Called when a node completes. */
    onNodeComplete?: (name: string) => void;
    /** Reconciliation mode forwarded to every reload in the cascade. */
    mode?: ReloadMode;
    /** Forwarded to every reload in the cascade. */
    ownedAttrs?: string[];
    /** Forwarded to every reload in the cascade. */
    preserveAttrs?: string[];
}

/** Tracks the timer and most recent reload for one partial. */
interface DebouncedReload {
    /** Restarts the timer after a call. */
    trigger: () => void;
    /** Runs the most recent reload when the timer fires. */
    latest: () => Promise<void>;
}

/** Maps partial names to their pending debounced reloads. */
const debounceRegistry = new Map<string, DebouncedReload>();

/**
 * Returns a promise that resolves after the specified number of milliseconds.
 *
 * @param ms - Duration in milliseconds.
 * @returns Promise that resolves after the delay.
 */
function delay(ms: number): Promise<void> {
    return new Promise(resolve => setTimeout(resolve, ms));
}

/**
 * Converts an args record with arbitrary values to one containing only string,
 * number, and boolean values suitable for passing to the partial reload endpoint.
 *
 * @param args - The record to convert.
 * @returns The converted record, or undefined if args is falsy.
 */
function toStringRecord(args: Record<string, unknown> | undefined): Record<string, string | number | boolean> | undefined {
    if (!args) {
        return undefined;
    }
    const result: Record<string, string | number | boolean> = {};
    for (const [key, value] of Object.entries(args)) {
        if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
            result[key] = value;
        } else if (value !== null && value !== undefined) {
            result[key] = String(value);
        }
    }
    return result;
}

/**
 * Sanitises an HTML string by parsing it through a template element
 * and stripping script tags and inline event handlers.
 *
 * @param html - The raw HTML string to sanitise.
 * @returns The sanitised HTML string.
 */
function sanitiseHTML(html: string): string {
    const template = document.createElement('template');
    template.innerHTML = html;
    template.content.querySelectorAll('script').forEach(s => s.remove());
    template.content.querySelectorAll('*').forEach(el => {
        for (const attr of Array.from(el.attributes)) {
            if (attr.name.startsWith('on')) {
                el.removeAttribute(attr.name);
            }
        }
    });
    const container = document.createElement('div');
    container.appendChild(template.content.cloneNode(true));
    return container.innerHTML;
}

/**
 * Applies an optimistic update to an element's DOM before the server responds.
 *
 * Accepts either an HTML string (replaces innerHTML) or an object with granular
 * mutation fields such as innerHTML, className, addClass, and removeClass.
 * HTML content is sanitised to prevent XSS by stripping script tags and
 * inline event handlers.
 *
 * @param element - The element to update.
 * @param optimistic - HTML string or mutation descriptor object.
 */
function applyOptimisticUpdate(element: HTMLElement, optimistic: unknown): void {
    if (typeof optimistic === 'string') {
        element.innerHTML = sanitiseHTML(optimistic);
    } else if (typeof optimistic === 'object' && optimistic !== null) {
        const opts = optimistic as Record<string, unknown>;
        if (typeof opts.innerHTML === 'string') {
            element.innerHTML = sanitiseHTML(opts.innerHTML);
        }
        if (typeof opts.className === 'string') {
            element.className = opts.className;
        }
        if (typeof opts.addClass === 'string') {
            element.classList.add(opts.addClass);
        }
        if (typeof opts.removeClass === 'string') {
            element.classList.remove(opts.removeClass);
        }
    }
}

/**
 * Issues the reload request via the partial handle. Routes through
 * `reloadWithOptions` only when the caller passed mode-related options so the
 * simple `reload(data)` path stays the default for existing callers.
 *
 * @param handle - The partial handle.
 * @param options - The reload options shared with {@link executeReload}.
 */
async function dispatchReload(
    handle: PartialHandle,
    options: Omit<ReloadOptions, 'retry' | 'debounce'>
): Promise<void> {
    const {args, mode, ownedAttrs, preserveAttrs} = options;
    const data = toStringRecord(args);
    if (mode !== undefined || ownedAttrs !== undefined || preserveAttrs !== undefined) {
        await handle.reloadWithOptions({data, mode, ownedAttrs, preserveAttrs});
        return;
    }
    await handle.reload(data);
}

/**
 * Executes a partial reload with retry logic and exponential backoff.
 *
 * Manages loading states, optimistic updates, and success/error callbacks.
 *
 * @param handle - The partial handle to reload.
 * @param options - Reload options (excluding retry and debounce, which are handled by the caller).
 * @param retriesLeft - Number of retry attempts remaining.
 * @param maxRetries - Total retry attempts configured (used for backoff calculation).
 */
async function executeReload(
    handle: PartialHandle,
    options: Omit<ReloadOptions, 'retry' | 'debounce'>,
    retriesLeft: number,
    maxRetries: number
): Promise<void> {
    const {loading = true, optimistic, onSuccess, onError} = options;

    try {
        if (optimistic !== undefined && handle.element) {
            applyOptimisticUpdate(handle.element, optimistic);
        }

        if (loading && handle.element) {
            applyLoadingIndicator(handle.element);
        }

        await dispatchReload(handle, options);

        onSuccess?.(handle.element?.innerHTML ?? '');
    } catch (error) {
        if (retriesLeft > 0) {
            const backoffDelay = Math.pow(2, maxRetries - retriesLeft) * RETRY_BACKOFF_BASE_MS;
            await delay(backoffDelay);
            return executeReload(handle, options, retriesLeft - 1, maxRetries);
        }

        console.error(`[pk] Failed to reload partial after ${maxRetries} retries:`, {
            name: handle.element?.getAttribute('data-partial'),
            error
        });
        onError?.(error as Error);
        throw error;
    } finally {
        if (loading && handle.element) {
            removeLoadingIndicator(handle.element);
        }
    }
}

/**
 * Writes the arguments to the URL before fetching the partial.
 *
 * Writing before the request keeps history in reload order. A partial without a
 * `partial_name` cannot be restored, so the write is skipped with a warning.
 *
 * @param handle - The partial handle.
 * @param name - The partial name.
 * @param mode - Whether to push or replace the history entry.
 * @param args - The reload arguments.
 * @returns The write, so a failed reload can undo it, or null when nothing was written.
 */
function recordReloadHistory(
    handle: PartialHandle,
    name: string,
    mode: PartialHistoryMode,
    args: Record<string, unknown> | undefined
): PartialHistoryWrite | null {
    const partialName = handle.element?.getAttribute('partial_name');
    if (!partialName) {
        console.warn(`[pk] reloadPartial: history for partial "${name}" skipped: the partial has no partial_name`);
        return null;
    }
    return writePartialHistory({
        mode,
        name: partialName,
        args,
        baseline: handle.element?.getAttribute('partial_props') ?? ''
    });
}

/**
 * Ends the rejection chain of a debounced reload. By then executeReload has logged the
 * failure and called onError, and no caller is left to handle it.
 */
function ignoreReportedFailure(): void {
    return undefined;
}

/**
 * Reloads one partial and applies the configured loading and retry options.
 *
 * History is written after debouncing and before the request. A failed reload undoes the
 * write if its entry is still current.
 *
 * @param nameOrElement - The partial name (matches partial_name attribute) or a partial
 * root element.
 * @param options - Reload options.
 */
export async function reloadPartial(nameOrElement: string | Element, options: ReloadOptions = {}): Promise<void> {
    const handle = partial(nameOrElement);
    const name = typeof nameOrElement === 'string'
        ? nameOrElement
        : (nameOrElement as HTMLElement).getAttribute('partial_name') ?? 'unknown';

    if (!handle.element) {
        console.warn(`[pk] reloadPartial: partial "${name}" not found`);
        reportDiagnostic({kind: 'partial-not-found', name, source: 'piko.partials.reload'});
        return;
    }

    const {retry = 0, debounce: debounceMs, history, ...reloadOpts} = options;
    const run = async (): Promise<void> => {
        const historyWrite = history ? recordReloadHistory(handle, name, history, reloadOpts.args) : null;
        try {
            await executeReload(handle, reloadOpts, retry, retry);
        } catch (error) {
            if (historyWrite) {
                undoPartialHistory(historyWrite);
            }
            throw error;
        }
    };

    if (debounceMs && debounceMs > 0) {
        let debounced = debounceRegistry.get(name);
        if (!debounced) {
            const created: DebouncedReload = {latest: run, trigger: () => undefined};
            created.trigger = debounce(() => {
                created.latest().catch(ignoreReportedFailure);
            }, debounceMs);
            debounced = created;
            debounceRegistry.set(name, debounced);
        }
        debounced.latest = run;
        debounced.trigger();
        return;
    }

    return run();
}

/**
 * Reloads multiple partials in parallel or sequential mode.
 *
 * @param names - Array of partial names to reload.
 * @param options - Group reload options.
 */
export async function reloadGroup(names: string[], options: ReloadGroupOptions = {}): Promise<void> {
    const {concurrency = 'parallel', args, loading, onProgress, mode, ownedAttrs, preserveAttrs} = options;
    const forwarded: ReloadOptions = {args, loading, mode, ownedAttrs, preserveAttrs};

    if (concurrency === 'parallel') {
        const promises = names.map((name, index) =>
            reloadPartial(name, forwarded)
                .then(() => {
                    onProgress?.(index + 1, names.length);
                })
        );
        await Promise.all(promises);
        return;
    }

    for (let i = 0; i < names.length; i++) {
        await reloadPartial(names[i], forwarded);
        onProgress?.(i + 1, names.length);
    }
}

/**
 * Sets up automatic refresh for a partial at a specified interval.
 *
 * @param name - The partial name.
 * @param options - Auto-refresh configuration.
 * @returns Cleanup function to stop the auto-refresh.
 */
export function autoRefresh(name: string, options: AutoRefreshOptions): () => void {
    const {interval, when, onError = 'retry', maxRetries = 3, mode, ownedAttrs, preserveAttrs} = options;
    const forwarded: ReloadOptions = {mode, ownedAttrs, preserveAttrs};

    let intervalId: ReturnType<typeof setInterval> | null = null;
    let retryCount = 0;
    let stopped = false;

    const refresh = async (): Promise<void> => {
        if (stopped) {
            return;
        }

        if (when && !when()) {
            return;
        }

        try {
            await reloadPartial(name, forwarded);
            retryCount = 0;
        } catch (error) {
            retryCount++;
            console.warn(`[pk] autoRefresh "${name}" failed (attempt ${retryCount}/${maxRetries}):`, error);

            if (onError === 'stop' || retryCount >= maxRetries) {
                if (intervalId !== null) {
                    clearInterval(intervalId);
                    intervalId = null;
                }
                stopped = true;
                console.error(`[pk] autoRefresh "${name}" stopped after ${retryCount} failures`);
            }
        }
    };

    intervalId = setInterval(() => void refresh(), interval);

    return () => {
        stopped = true;
        if (intervalId !== null) {
            clearInterval(intervalId);
            intervalId = null;
        }
    };
}

/**
 * Reloads partials in dependency order (parent first, then children).
 *
 * @param tree - The cascade tree root node.
 * @param options - Cascade reload options.
 */
export async function reloadCascade(tree: CascadeNode, options: CascadeOptions = {}): Promise<void> {
    const {args, onNodeComplete, mode, ownedAttrs, preserveAttrs} = options;

    await reloadPartial(tree.name, {args, mode, ownedAttrs, preserveAttrs});
    onNodeComplete?.(tree.name);

    if (tree.children && tree.children.length > 0) {
        await Promise.all(
            tree.children.map(child => reloadCascade(child, options))
        );
    }
}

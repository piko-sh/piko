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

import {type WindowOperations, browserWindowOperations} from '@/core/BrowserAPIs';
import type {RemoteRenderOptions} from '@/core/RemoteRenderer';
import {hasInFlightReload, partial} from '@/pk/partial';

/**
 * Controls how a reload or render writes its arguments to history.
 * `push` adds an entry and `replace` updates the current entry.
 */
export type PartialHistoryMode = 'push' | 'replace';

/** Names the partial records in `history.state`. */
export const PARTIAL_HISTORY_STATE_KEY = 'pkPartials';

/** Limits the number of arguments in one history write. */
export const MAX_HISTORY_ARGS = 16;

/** Limits the string length of an argument. */
export const MAX_HISTORY_VALUE_LENGTH = 512;

/** Limits the URL length after a history write. */
export const MAX_HISTORY_URL_LENGTH = 2048;

/** Limits the number of partials tracked in one entry. */
export const MAX_HISTORY_RECORDS = 8;

/** Limits stored partial names and selectors. */
const MAX_HISTORY_NAME_LENGTH = 256;

/** Limits the saved query string length. */
const MAX_HISTORY_BASELINE_LENGTH = 2048;

/**
 * Allows a letter followed by up to 63 letters, digits, underscores,
 * periods or hyphens. The first letter excludes reserved keys such as `_f`.
 */
const HISTORY_KEY_PATTERN = /^[A-Za-z][A-Za-z0-9_.-]{0,63}$/;

/** Records how to patch the same element on Back or Forward. */
export interface RemoteHistoryTarget {
    /** Holds the same-origin path and query of the remote fragment. */
    src: string;
    /** Selects whether to find the target by `partial_name` or `id`. */
    by: 'partial' | 'id';
    /** Selects the source element in the fetched HTML. */
    querySelector?: string;
    /** Selects how to apply the fetched HTML. */
    patchMethod?: 'replace' | 'morph';
    /** Limits the patch to the target's children. */
    childrenOnly?: boolean;
}

/** Describes one partial that a history entry can restore. */
export interface PartialHistoryRecord {
    /** Identifies the partial or the remote render target. */
    name: string;
    /** Lists the query parameters owned by this partial. */
    keys: string[];
    /** Stores the arguments to use when a parameter is absent from the URL. */
    baseline?: string;
    /**
     * Stores the arguments before the first history write so Back or Forward
     * can reset the partial when the destination no longer tracks it.
     */
    initial?: string;
    /** Stores the source and patch settings for a remote target. */
    remote?: RemoteHistoryTarget;
}

/** Describes a partial reload or render to record in history. */
export interface PartialHistoryRequest {
    /** Selects whether to push an entry or replace the current one. */
    mode: PartialHistoryMode;
    /** Identifies the partial or remote render target. */
    name: string;
    /** Supplies the arguments to write to the URL. */
    args: Record<string, unknown> | undefined;
    /** Stores the current arguments for Back to restore. */
    baseline?: string;
    /** Supplies the source and patch settings of a remote target. */
    remote?: RemoteHistoryTarget;
}

/**
 * Restores partials recorded in a history entry.
 * Partials tracked only by the previous entry return to their original arguments.
 *
 * @param records - The records of the destination entry.
 * @param location - The destination location.
 * @param previousRecords - The records of the entry being left.
 * @returns A promise that rejects on a render failure, or null when navigation is needed.
 */
export type PartialHistoryRestorer = (
    records: PartialHistoryRecord[],
    location: Location,
    previousRecords?: PartialHistoryRecord[]
) => Promise<void> | null;

/**
 * Fetches and patches remote content to restore a history entry.
 *
 * @param options - The fragment source and patch settings.
 * @returns True when the render succeeds or is superseded, and false otherwise.
 */
export type RemoteRenderFunction = (options: RemoteRenderOptions) => Promise<boolean>;

/**
 * Stores the information needed to undo a failed render's history
 * write.
 */
export interface PartialHistoryWrite {
    /** Records whether the write pushed an entry or replaced it. */
    mode: PartialHistoryMode;
    /** Stores the URL after the write. */
    href: string;
    /** Stores the URL before the write. */
    previousHref: string;
    /** Stores the history state before the write. */
    previousState: unknown;
    /** Stores the partial records before the write. */
    previousRecords: PartialHistoryRecord[];
}

/**
 * Keeps the partial records for the visible page. The browser exposes
 * only the destination entry's state during Back or Forward.
 */
let shownRecords: PartialHistoryRecord[] = [];

/**
 * Maps targets to their visible content keys.
 * A target without a key is rendering or shows unknown content.
 */
const shownRemoteRenders = new WeakMap<HTMLElement, string>();

/**
 * Logs why a reload or render proceeds without writing history.
 *
 * @param name - The partial or target name.
 * @param reason - Why the arguments cannot go into the URL.
 */
function warnHistorySkipped(name: string, reason: string): void {
    console.warn(`[pk] history for partial "${name}" skipped: ${reason}`);
}

/**
 * Converts an argument to its query parameter value.
 *
 * @param value - The argument value.
 * @returns The string form, null to drop the argument, or undefined when the value
 * cannot be represented in a URL.
 */
function historyValueToString(value: unknown): string | null | undefined {
    if (value === null || value === undefined) {
        return null;
    }
    if (typeof value === 'string') {
        return value;
    }
    if (typeof value === 'boolean') {
        return String(value);
    }
    if (typeof value === 'number' && Number.isFinite(value)) {
        return String(value);
    }
    return undefined;
}

/**
 * Checks the URL argument limits and converts values to strings.
 * Names must match {@link HISTORY_KEY_PATTERN}. Null and undefined values are dropped.
 * Other values must be strings, finite numbers or booleans within the length limit.
 *
 * @param name - The partial name, used in warnings.
 * @param args - The arguments to validate.
 * @returns The validated arguments, or null when any argument is invalid.
 */
export function validateHistoryArgs(name: string, args: Record<string, unknown> | undefined): Map<string, string> | null {
    const result = new Map<string, string>();
    const entries = Object.entries(args ?? {});
    if (entries.length > MAX_HISTORY_ARGS) {
        warnHistorySkipped(name, `more than ${MAX_HISTORY_ARGS} arguments`);
        return null;
    }
    for (const [key, value] of entries) {
        if (!HISTORY_KEY_PATTERN.test(key)) {
            warnHistorySkipped(name, `argument name "${key.slice(0, MAX_HISTORY_NAME_LENGTH)}" is not allowed in the URL`);
            return null;
        }
        const text = historyValueToString(value);
        if (text === undefined) {
            warnHistorySkipped(name, `argument "${key}" must be a string, finite number or boolean`);
            return null;
        }
        if (text === null) {
            continue;
        }
        if (text.length > MAX_HISTORY_VALUE_LENGTH) {
            warnHistorySkipped(name, `argument "${key}" is longer than ${MAX_HISTORY_VALUE_LENGTH} characters`);
            return null;
        }
        result.set(key, text);
    }
    return result;
}

/**
 * Checks that a stored value is a string within the length limit.
 *
 * @param value - The value to check.
 * @param maxLength - The longest accepted string.
 * @returns Whether the value is a string within the bound.
 */
function isBoundedString(value: unknown, maxLength: number): value is string {
    return typeof value === 'string' && value.length <= maxLength;
}

/**
 * Validates the remote target stored in a history record.
 *
 * @param value - The stored remote target.
 * @returns The target, or null when it is malformed.
 */
function parseRemoteTarget(value: unknown): RemoteHistoryTarget | null {
    if (typeof value !== 'object' || value === null) {
        return null;
    }
    const candidate = value as Record<string, unknown>;
    if (!isBoundedString(candidate.src, MAX_HISTORY_URL_LENGTH) || !candidate.src.startsWith('/') || candidate.src.startsWith('//')) {
        return null;
    }
    if (candidate.by !== 'partial' && candidate.by !== 'id') {
        return null;
    }
    const target: RemoteHistoryTarget = {src: candidate.src, by: candidate.by};
    if (isBoundedString(candidate.querySelector, MAX_HISTORY_NAME_LENGTH)) {
        target.querySelector = candidate.querySelector;
    }
    if (candidate.patchMethod === 'replace' || candidate.patchMethod === 'morph') {
        target.patchMethod = candidate.patchMethod;
    }
    if (typeof candidate.childrenOnly === 'boolean') {
        target.childrenOnly = candidate.childrenOnly;
    }
    return target;
}

/**
 * Validates a partial's stored history record.
 *
 * @param value - The stored record.
 * @returns The record, or null when it is malformed.
 */
function parseRecord(value: unknown): PartialHistoryRecord | null {
    if (typeof value !== 'object' || value === null) {
        return null;
    }
    const candidate = value as Record<string, unknown>;
    if (!isBoundedString(candidate.name, MAX_HISTORY_NAME_LENGTH) || candidate.name === '') {
        return null;
    }
    if (!Array.isArray(candidate.keys) || candidate.keys.length > MAX_HISTORY_ARGS) {
        return null;
    }
    const keys = candidate.keys as unknown[];
    if (!keys.every(key => typeof key === 'string' && HISTORY_KEY_PATTERN.test(key))) {
        return null;
    }
    const record: PartialHistoryRecord = {name: candidate.name, keys: keys as string[]};
    if (isBoundedString(candidate.baseline, MAX_HISTORY_BASELINE_LENGTH)) {
        record.baseline = candidate.baseline;
    }
    if (isBoundedString(candidate.initial, MAX_HISTORY_BASELINE_LENGTH)) {
        record.initial = candidate.initial;
    }
    if (candidate.remote !== undefined) {
        const remote = parseRemoteTarget(candidate.remote);
        if (!remote) {
            return null;
        }
        record.remote = remote;
    }
    return record;
}

/**
 * Reads and validates the partial records in `history.state`.
 * A malformed record or an oversized list causes the whole list to be ignored.
 *
 * @param state - The history state.
 * @returns The records, or an empty list when there are none or they are invalid.
 */
export function readPartialHistoryRecords(state: unknown): PartialHistoryRecord[] {
    if (typeof state !== 'object' || state === null) {
        return [];
    }
    const stored = (state as Record<string, unknown>)[PARTIAL_HISTORY_STATE_KEY];
    if (!Array.isArray(stored) || stored.length > MAX_HISTORY_RECORDS) {
        return [];
    }
    const records: PartialHistoryRecord[] = [];
    for (const value of stored as unknown[]) {
        const record = parseRecord(value);
        if (!record) {
            return [];
        }
        records.push(record);
    }
    return records;
}

/**
 * Copies the list and adds or replaces a record by name.
 *
 * @param records - The existing records.
 * @param record - The record to add or replace.
 * @returns The new list, or null when it would exceed {@link MAX_HISTORY_RECORDS}.
 */
function upsertRecord(records: PartialHistoryRecord[], record: PartialHistoryRecord): PartialHistoryRecord[] | null {
    const others = records.filter(existing => existing.name !== record.name);
    if (others.length >= MAX_HISTORY_RECORDS) {
        return null;
    }
    return [...others, record];
}

/**
 * Makes a shallow copy of a history state object.
 *
 * @param state - The current history state.
 * @returns A shallow copy, or an empty object when the state is not an object.
 */
function copyState(state: unknown): Record<string, unknown> {
    if (typeof state !== 'object' || state === null) {
        return {};
    }
    return {...(state as Record<string, unknown>)};
}

/**
 * Writes arguments to the URL and records their owner in history.
 *
 * The write replaces only the parameters owned by the partial. A push first marks the
 * current entry with the partial's original arguments so Back can restore them. Invalid
 * arguments or a write that exceeds the URL or record limits trigger a warning.
 *
 * @param request - The partial, its arguments and the history mode.
 * @param windowOps - Window operations, defaulting to the browser window.
 * @returns The write, for {@link undoPartialHistory}, or null when nothing was written.
 */
export function writePartialHistory(
    request: PartialHistoryRequest,
    windowOps: WindowOperations = browserWindowOperations
): PartialHistoryWrite | null {
    const {mode, name} = request;
    const args = validateHistoryArgs(name, request.args);
    if (!args) {
        return null;
    }

    const currentHref = windowOps.getLocationHref();
    const currentState = windowOps.getHistoryState();
    const currentRecords = readPartialHistoryRecords(currentState);
    const previous = currentRecords.find(record => record.name === name);

    const url = new URL(currentHref);
    for (const key of previous?.keys ?? []) {
        url.searchParams.delete(key);
    }
    for (const [key, value] of args) {
        url.searchParams.set(key, value);
    }
    if (url.href.length > MAX_HISTORY_URL_LENGTH) {
        warnHistorySkipped(name, `the URL would be longer than ${MAX_HISTORY_URL_LENGTH} characters`);
        return null;
    }

    const keys = [...args.keys()];
    const nextRecords = upsertRecord(currentRecords, nextRecord(request, keys, previous));
    if (!nextRecords) {
        warnHistorySkipped(name, `a history entry tracks at most ${MAX_HISTORY_RECORDS} partials`);
        return null;
    }

    const write: PartialHistoryWrite = {
        mode,
        href: url.href,
        previousHref: currentHref,
        previousState: currentState,
        previousRecords: shownRecords
    };
    const scrollY = windowOps.getScrollY();
    if (mode === 'replace') {
        windowOps.historyReplaceState({...copyState(currentState), scrollY, [PARTIAL_HISTORY_STATE_KEY]: nextRecords}, '', url.href);
        shownRecords = nextRecords;
        return write;
    }

    const baselineRecords = previous ? currentRecords : upsertRecord(currentRecords, baselineRecord(request, keys));
    windowOps.historyReplaceState({...copyState(currentState), scrollY, [PARTIAL_HISTORY_STATE_KEY]: baselineRecords}, '', currentHref);
    windowOps.historyPushState({scrollY, [PARTIAL_HISTORY_STATE_KEY]: nextRecords}, '', url.href);
    shownRecords = nextRecords;
    return write;
}

/**
 * Restores the prior URL and state after a failed reload or render.
 *
 * A push is undone with Back, while a replacement is undone in place. The undo is skipped
 * when the address bar has moved on since the write.
 *
 * @param write - The write to undo.
 * @param windowOps - Window operations, defaulting to the browser window.
 */
export function undoPartialHistory(write: PartialHistoryWrite, windowOps: WindowOperations = browserWindowOperations): void {
    if (windowOps.getLocationHref() !== write.href) {
        return;
    }
    if (write.mode === 'push') {
        windowOps.historyBack();
        return;
    }
    windowOps.historyReplaceState(write.previousState, '', write.previousHref);
    shownRecords = write.previousRecords;
}

/**
 * Returns the stored records for the visible page.
 *
 * @returns The shared records array, which is empty when the entry tracks no partials.
 */
export function shownPartialHistoryRecords(): PartialHistoryRecord[] {
    return shownRecords;
}

/**
 * Stores the supplied record array for the visible page.
 *
 * @param records - The records of the entry on screen.
 */
export function noteShownPartialHistory(records: PartialHistoryRecord[]): void {
    shownRecords = records;
}

/**
 * Builds the record for the new or replaced history entry.
 * The record carries the partial's original arguments forward for Back and Forward.
 *
 * @param request - The history request.
 * @param keys - The argument names the write puts in the URL.
 * @param previous - The partial's record on the current entry, if any.
 * @returns The record.
 */
function nextRecord(request: PartialHistoryRequest, keys: string[], previous: PartialHistoryRecord | undefined): PartialHistoryRecord {
    const record: PartialHistoryRecord = {name: request.name, keys, remote: request.remote};
    const initial = previous ? (previous.initial ?? previous.baseline) : request.baseline;
    if (initial !== undefined && initial.length <= MAX_HISTORY_BASELINE_LENGTH) {
        record.initial = initial;
    }
    return record;
}

/**
 * Records the partial's arguments before its first push.
 *
 * @param request - The history request.
 * @param keys - The argument names the push writes.
 * @returns A record owning the same keys, with the baseline when it is within bounds.
 */
function baselineRecord(request: PartialHistoryRequest, keys: string[]): PartialHistoryRecord {
    const record: PartialHistoryRecord = {name: request.name, keys, remote: request.remote};
    if (request.baseline !== undefined && request.baseline.length <= MAX_HISTORY_BASELINE_LENGTH) {
        record.baseline = request.baseline;
    }
    return record;
}

/**
 * Reads the partial's owned parameters from the destination URL.
 * An owned parameter absent from the URL keeps its baseline argument, if any.
 *
 * @param record - The history record.
 * @param location - The location after the popstate.
 * @returns The arguments to reload the partial with.
 */
export function restoredArgs(record: PartialHistoryRecord, location: Location): Record<string, string> {
    const args: Record<string, string> = Object.fromEntries(new URLSearchParams(record.baseline ?? ''));
    const query = new URLSearchParams(location.search);
    for (const key of record.keys) {
        const value = query.get(key);
        if (value !== null) {
            args[key] = value;
        }
    }
    return args;
}

/**
 * Orders arguments by name for comparison.
 *
 * @param args - The arguments.
 * @returns A query string with the parameters sorted by name.
 */
function canonicalQuery(args: Record<string, string>): string {
    const params = new URLSearchParams(args);
    params.sort();
    return params.toString();
}

/**
 * Identifies remote content by its source and arguments.
 *
 * @param src - The same-origin path and query of the remote content.
 * @param args - The render arguments.
 * @returns The path followed by the arguments in a stable order.
 */
export function remoteRenderKey(src: string, args: Record<string, string | number> | undefined): string {
    const textArgs: Record<string, string> = {};
    for (const [key, value] of Object.entries(args ?? {})) {
        textArgs[key] = String(value);
    }
    return `${src}?${canonicalQuery(textArgs)}`;
}

/**
 * Clears a target's visible content key while a new render runs.
 *
 * @param element - The render target.
 * @returns The key of what the target showed, if known.
 */
export function beginRemoteRender(element: HTMLElement): string | undefined {
    const shown = shownRemoteRenders.get(element);
    shownRemoteRenders.delete(element);
    return shown;
}

/**
 * Records the content key of a target after a render ends.
 *
 * @param element - The render target.
 * @param key - The key of what it now shows, or undefined when that is unknown.
 */
export function settleRemoteRender(element: HTMLElement, key: string | undefined): void {
    if (key === undefined) {
        shownRemoteRenders.delete(element);
        return;
    }
    shownRemoteRenders.set(element, key);
}

/**
 * Finds the element a remote render record identifies.
 *
 * @param record - The record with a remote target.
 * @param remote - The record's remote target.
 * @returns The element, or null when it is not on the page.
 */
function findRemoteTarget(record: PartialHistoryRecord, remote: RemoteHistoryTarget): HTMLElement | null {
    if (remote.by === 'id') {
        return document.getElementById(record.name);
    }
    return partial(record.name).element;
}

/**
 * Prepares a partial reload or remote render for a history restore.
 *
 * @param record - The record to render.
 * @param args - The arguments to show.
 * @param remoteRender - Renders remote content, if available.
 * @returns A function that starts the render, a no-op when the partial already shows
 * these arguments, or null when the record cannot be rendered in place.
 */
function planRender(
    record: PartialHistoryRecord,
    args: Record<string, string>,
    remoteRender: RemoteRenderFunction | undefined
): (() => Promise<void>) | null {
    if (record.remote) {
        return planRemoteRender(record, record.remote, args, remoteRender);
    }
    const handle = partial(record.name);
    const element = handle.element;
    if (!element) {
        return null;
    }
    const current = Object.fromEntries(new URLSearchParams(element.getAttribute('partial_props') ?? ''));
    if (!hasInFlightReload(element) && canonicalQuery(current) === canonicalQuery(args)) {
        return () => Promise.resolve();
    }
    return () => handle.reloadWithOptions({data: args});
}

/**
 * Prepares a remote patch for a history restore.
 *
 * @param record - The record to render.
 * @param remote - The record's remote target.
 * @param args - The arguments to show.
 * @param remoteRender - Renders remote content, if available.
 * @returns A function that starts the render and rejects when it fails, a no-op when
 * the target already shows these arguments, or null when the target is not on the page.
 */
function planRemoteRender(
    record: PartialHistoryRecord,
    remote: RemoteHistoryTarget,
    args: Record<string, string>,
    remoteRender: RemoteRenderFunction | undefined
): (() => Promise<void>) | null {
    const element = findRemoteTarget(record, remote);
    if (!element || !remoteRender) {
        return null;
    }
    if (shownRemoteRenders.get(element) === remoteRenderKey(remote.src, args)) {
        return () => Promise.resolve();
    }
    return async () => {
        const rendered = await remoteRender({
            src: remote.src,
            args,
            patchLocation: element,
            querySelector: remote.querySelector,
            patchMethod: remote.patchMethod,
            childrenOnly: remote.childrenOnly
        });
        if (!rendered) {
            throw new Error(`Remote render of "${record.name}" from ${remote.src} failed`);
        }
    };
}

/**
 * Prepares a partial to display its original arguments.
 *
 * @param record - The partial's record on the entry being left.
 * @param remoteRender - Renders remote content, if available.
 * @returns A function that starts the render, or null when the arguments to reset to
 * are unknown or the partial is not on the page.
 */
function planReset(record: PartialHistoryRecord, remoteRender: RemoteRenderFunction | undefined): (() => Promise<void>) | null {
    const initial = record.initial ?? record.baseline;
    if (initial === undefined) {
        return null;
    }
    return planRender(record, Object.fromEntries(new URLSearchParams(initial)), remoteRender);
}

/**
 * Creates the router's in-place history restorer.
 *
 * Every required partial must be restorable before any render starts. A partial already
 * showing the requested arguments is left alone unless a reload is in flight. Each
 * partial tracked only by the entry being left is reset to its original arguments.
 * Restoration leaves history unchanged.
 *
 * @param remoteRender - Renders remote content. Without it, entries written by
 * remote renders cannot be restored in place.
 * @returns The restorer.
 */
export function createPartialHistoryRestorer(remoteRender?: RemoteRenderFunction): PartialHistoryRestorer {
    return (records, location, previousRecords = []) => {
        const plans: Array<() => Promise<void>> = [];
        for (const record of records) {
            const plan = planRender(record, restoredArgs(record, location), remoteRender);
            if (!plan) {
                return null;
            }
            plans.push(plan);
        }
        const restoredNames = new Set(records.map(record => record.name));
        for (const record of previousRecords) {
            if (restoredNames.has(record.name)) {
                continue;
            }
            const plan = planReset(record, remoteRender);
            if (!plan) {
                return null;
            }
            plans.push(plan);
        }
        return Promise.all(plans.map(plan => plan())).then(() => undefined);
    };
}

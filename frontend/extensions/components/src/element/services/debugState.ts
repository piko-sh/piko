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

import {truncateText} from '../../../../../shared/utils/debugTrace';

/** Largest number of values visited in one snapshot. */
const MAX_STATE_NODES = 128;

/** Largest number of keys read from one object. */
const MAX_STATE_KEYS = 64;

/** Deepest level of nesting read. */
const MAX_STATE_DEPTH = 3;

/** Longest string value kept, in UTF-16 code units. */
const MAX_STATE_STRING = 256;

/** Longest key kept, in UTF-16 code units. */
const MAX_STATE_KEY = 128;

/** A bounded, structural copy of a component's state. */
export interface StateSnapshot {
    /** Format identifier of the snapshot. */
    schema: string;
    /** The copied state. */
    state: unknown;
    /** Whether any limit cut the copy short. */
    truncated: boolean;
    /** The limits applied to the copy. */
    limits: {nodes: number; keys: number; depth: number; string: number};
    /** Always false: getters are labelled, never run. */
    getters_executed: false;
}

/** Running totals shared by every step of one snapshot. */
interface SnapshotWalk {
    /** Values that may still be visited. */
    budget: number;
    /** Whether any limit cut the copy short. */
    truncated: boolean;
    /** Objects already visited, to detect cycles. */
    seen: WeakSet<object>;
}

/**
 * Copies a primitive value, cutting long strings.
 *
 * @param walk - The snapshot totals.
 * @param input - A value that is not an object.
 * @returns The copied value, or a label for functions, symbols and bigints.
 */
function copyPrimitive(walk: SnapshotWalk, input: unknown): unknown {
    if (typeof input === 'string') {
        if (input.length > MAX_STATE_STRING) {
            walk.truncated = true;
        }
        return truncateText(input, MAX_STATE_STRING);
    }
    if (input === null || input === undefined || typeof input === 'number' || typeof input === 'boolean') {
        return input;
    }
    return `[${typeof input}]`;
}

/**
 * Copies the own data properties of an object. Accessors are labelled, never
 * run.
 *
 * @param walk - The snapshot totals.
 * @param input - The object to copy.
 * @param depth - The nesting level of the object.
 * @returns The copied object.
 */
function copyObject(walk: SnapshotWalk, input: object, depth: number): Record<string, unknown> {
    const result: Record<string, unknown> = Object.create(null) as Record<string, unknown>;
    const keys = Object.getOwnPropertyNames(input);
    if (keys.length > MAX_STATE_KEYS) {
        walk.truncated = true;
    }
    for (const key of keys.slice(0, MAX_STATE_KEYS)) {
        if (walk.budget <= 0) {
            walk.truncated = true;
            break;
        }
        const descriptor = Object.getOwnPropertyDescriptor(input, key);
        result[truncateText(key, MAX_STATE_KEY)] = descriptor && 'value' in descriptor
            ? visitValue(walk, descriptor.value, depth + 1)
            : '[accessor]';
    }
    return result;
}

/**
 * Copies one value of the state.
 *
 * @param walk - The snapshot totals.
 * @param input - The value to copy.
 * @param depth - The nesting level of the value.
 * @returns The copied value or a label.
 */
function visitValue(walk: SnapshotWalk, input: unknown, depth: number): unknown {
    if (--walk.budget < 0) {
        walk.truncated = true;
        return '[budget]';
    }
    if (input === null || typeof input !== 'object') {
        return copyPrimitive(walk, input);
    }
    if (walk.seen.has(input)) {
        return '[circular]';
    }
    if (depth >= MAX_STATE_DEPTH) {
        walk.truncated = true;
        return '[object]';
    }
    walk.seen.add(input);
    try {
        return copyObject(walk, input, depth);
    } catch {
        return '[uninspectable]';
    }
}

/**
 * Takes a bounded, structural copy of a component's state. Only property
 * descriptors are read, so getters, functions and toJSON never run. The
 * caller passes the raw state object; framework proxies define no traps for
 * property listing or descriptors, so any nested framework proxy is safe to
 * read. A foreign proxy may still run its own traps.
 *
 * @param value - The raw state object.
 * @returns The snapshot.
 */
export function snapshotState(value: unknown): StateSnapshot {
    const walk: SnapshotWalk = {budget: MAX_STATE_NODES, truncated: false, seen: new WeakSet<object>()};
    const state = visitValue(walk, value, 0);
    return {
        schema: 'piko.component-state/1',
        state,
        truncated: walk.truncated,
        limits: {nodes: MAX_STATE_NODES, keys: MAX_STATE_KEYS, depth: MAX_STATE_DEPTH, string: MAX_STATE_STRING},
        getters_executed: false
    };
}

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

import {describe, it, expect, vi} from 'vitest';
import {snapshotState} from './debugState';
import {makeReactive, toRaw} from '../../reactivity/makeReactive';

/**
 * Returns the copied state of a snapshot as a record.
 *
 * @param state - The snapshot's state field.
 * @returns The state as a record.
 */
function stateRecord(state: unknown): Record<string, unknown> {
    expect(typeof state).toBe('object');
    return state as Record<string, unknown>;
}

describe('snapshotState', () => {
    it('does not invoke getters or toJSON, nor schedule a render', () => {
        const getter = vi.fn();
        const render = vi.fn();
        const toJSON = vi.fn();
        const value = makeReactive({
            a: 1,
            get secret(): unknown {
                return getter();
            },
            toJSON
        }, {scheduleRender: render});

        const result = snapshotState(toRaw(value));
        const state = stateRecord(result.state);

        expect(state.a).toBe(1);
        expect(state.secret).toBe('[accessor]');
        expect(state.toJSON).toBe('[function]');
        expect(result.getters_executed).toBe(false);
        expect(getter).not.toHaveBeenCalled();
        expect(toJSON).not.toHaveBeenCalled();
        expect(render).not.toHaveBeenCalled();
    });

    it('reads nested framework proxies without running their getters', () => {
        const getter = vi.fn();
        const value = makeReactive({
            child: {
                get secret(): unknown {
                    return getter();
                }
            }
        }, {scheduleRender: vi.fn()});
        const raw = toRaw(value);
        raw.child = value.child;

        const state = stateRecord(snapshotState(raw).state);

        expect(stateRecord(state.child).secret).toBe('[accessor]');
        expect(getter).not.toHaveBeenCalled();
    });

    it('bounds long strings, wide objects and cycles', () => {
        const value: Record<string, unknown> = {long: 'x'.repeat(500)};
        value.self = value;
        for (let index = 0; index < 100; index++) {
            value[`a${index}`] = {deep: {next: {ignored: true}}};
        }

        const result = snapshotState(value);
        const state = stateRecord(result.state);

        expect(result.truncated).toBe(true);
        expect(state.long).toHaveLength(256);
        expect(state.self).toBe('[circular]');
        expect(Object.keys(state).length).toBeLessThanOrEqual(64);
    });

    it('stops at the depth limit', () => {
        const result = snapshotState({one: {two: {three: {four: true}}}});
        const one = stateRecord(stateRecord(result.state).one);

        expect(stateRecord(one.two).three).toBe('[object]');
        expect(result.truncated).toBe(true);
    });

    it('never splits a surrogate pair when cutting a string', () => {
        const value = {text: `${'x'.repeat(255)}\u{1F600}`};

        const state = stateRecord(snapshotState(value).state);

        expect(state.text).toBe('x'.repeat(255));
    });

    it('labels values that cannot be copied', () => {
        const state = stateRecord(snapshotState({count: 1n, tag: Symbol('tag'), missing: undefined}).state);

        expect(state.count).toBe('[bigint]');
        expect(state.tag).toBe('[symbol]');
        expect(state.missing).toBeUndefined();
    });

    it('reports an object whose properties cannot be listed', () => {
        const hostile = new Proxy({}, {
            ownKeys(): never {
                throw new Error('blocked');
            }
        });

        expect(snapshotState(hostile).state).toBe('[uninspectable]');
    });

    it('copies a primitive state unchanged', () => {
        const result = snapshotState(42);

        expect(result.state).toBe(42);
        expect(result.truncated).toBe(false);
    });
});

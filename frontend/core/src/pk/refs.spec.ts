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

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { createRefs, refs } from '@/pk/refs';
import {registerDiagnosticEmitter} from '@/services/DiagnosticReporter';
import {_endPageVisit} from '@/pk/lifecycle';

describe('refs (PK Scoped Refs)', () => {
    let testContainer: HTMLDivElement;

    beforeEach(() => {
        testContainer = document.createElement('div');
        document.body.appendChild(testContainer);
    });

    afterEach(() => {
        testContainer.remove();
        vi.clearAllMocks();
    });

    describe('createRefs()', () => {
        it('should return element with matching p-ref attribute', () => {
            const refEl = document.createElement('button');
            refEl.setAttribute('p-ref', 'myButton');
            testContainer.appendChild(refEl);

            const scopedRefs = createRefs(testContainer);

            expect(scopedRefs.myButton).toBe(refEl);
        });

        it('should return null and warn for non-existent ref', () => {
            const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
            const scopedRefs = createRefs(testContainer);

            const result = scopedRefs.nonexistent;

            expect(result).toBeNull();
            expect(warnSpy).toHaveBeenCalledWith(
                expect.stringContaining('ref "nonexistent" not found')
            );

            warnSpy.mockRestore();
        });

        it('sends one diagnostic event for a missing ref however often it is read', () => {
            vi.spyOn(console, 'warn').mockImplementation(() => {});
            const emitter = vi.fn();
            registerDiagnosticEmitter(emitter);
            emitter.mockClear();
            _endPageVisit();
            const partialRoot = document.createElement('div');
            partialRoot.setAttribute('partial', 'cart-partial');
            testContainer.appendChild(partialRoot);
            const scopedRefs = createRefs(partialRoot);

            expect(scopedRefs.missingRef).toBeNull();
            expect(scopedRefs.missingRef).toBeNull();

            expect(emitter).toHaveBeenCalledTimes(1);
            expect(emitter.mock.calls[0][0]).toMatchObject({
                kind: 'ref-not-found',
                name: 'missingRef',
                context: 'cart-partial',
                source: 'pk.refs'
            });
        });

        it('should scope queries to provided element', () => {
            const outsideEl = document.createElement('div');
            outsideEl.setAttribute('p-ref', 'outsideRef');
            document.body.appendChild(outsideEl);

            const insideEl = document.createElement('div');
            insideEl.setAttribute('p-ref', 'insideRef');
            testContainer.appendChild(insideEl);

            const scopedRefs = createRefs(testContainer);

            const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});

            expect(scopedRefs.insideRef).toBe(insideEl);
            expect(scopedRefs.outsideRef).toBeNull();

            outsideEl.remove();
            warnSpy.mockRestore();
        });

        it('should lazily query elements', () => {
            const scopedRefs = createRefs(testContainer);

            const lateEl = document.createElement('input');
            lateEl.setAttribute('p-ref', 'lateAddition');
            testContainer.appendChild(lateEl);

            expect(scopedRefs.lateAddition).toBe(lateEl);
        });

        it('should handle multiple refs in same scope', () => {
            const input = document.createElement('input');
            input.setAttribute('p-ref', 'emailInput');
            testContainer.appendChild(input);

            const button = document.createElement('button');
            button.setAttribute('p-ref', 'submitBtn');
            testContainer.appendChild(button);

            const form = document.createElement('form');
            form.setAttribute('p-ref', 'mainForm');
            testContainer.appendChild(form);

            const scopedRefs = createRefs(testContainer);

            expect(scopedRefs.emailInput).toBe(input);
            expect(scopedRefs.submitBtn).toBe(button);
            expect(scopedRefs.mainForm).toBe(form);
        });

        it('should handle nested refs', () => {
            const outer = document.createElement('div');
            outer.setAttribute('p-ref', 'outer');
            testContainer.appendChild(outer);

            const inner = document.createElement('span');
            inner.setAttribute('p-ref', 'inner');
            outer.appendChild(inner);

            const scopedRefs = createRefs(testContainer);

            expect(scopedRefs.outer).toBe(outer);
            expect(scopedRefs.inner).toBe(inner);
        });

        it('should return first matching element if duplicates exist', () => {
            const first = document.createElement('div');
            first.setAttribute('p-ref', 'duplicate');
            first.id = 'first';
            testContainer.appendChild(first);

            const second = document.createElement('div');
            second.setAttribute('p-ref', 'duplicate');
            second.id = 'second';
            testContainer.appendChild(second);

            const scopedRefs = createRefs(testContainer);

            expect(scopedRefs.duplicate).toBe(first);
        });

        it('should handle special proxy traps correctly', () => {
            const scopedRefs = createRefs(testContainer);

            expect((scopedRefs as Record<string, unknown>).then).toBeUndefined();

            const symKey = Symbol('test');
            expect((scopedRefs as Record<symbol, unknown>)[symKey]).toBeUndefined();
        });
    });

    describe('refs (global)', () => {
        it('should be scoped to document.body', () => {
            const bodyEl = document.createElement('div');
            bodyEl.setAttribute('p-ref', 'bodyLevelRef');
            document.body.appendChild(bodyEl);

            expect(refs.bodyLevelRef).toBe(bodyEl);

            bodyEl.remove();
        });

        it('should find refs anywhere in body', () => {
            const deepEl = document.createElement('span');
            deepEl.setAttribute('p-ref', 'deepRef');
            testContainer.appendChild(deepEl);

            expect(refs.deepRef).toBe(deepEl);
        });
    });

    describe('integration', () => {
        it('should work with dynamically created and destroyed elements', () => {
            const scopedRefs = createRefs(testContainer);
            const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});

            expect(scopedRefs.dynamic).toBeNull();
            warnSpy.mockClear();

            const dynamicEl = document.createElement('div');
            dynamicEl.setAttribute('p-ref', 'dynamic');
            testContainer.appendChild(dynamicEl);

            expect(scopedRefs.dynamic).toBe(dynamicEl);

            dynamicEl.remove();

            expect(scopedRefs.dynamic).toBeNull();

            warnSpy.mockRestore();
        });

        it('should support common use case of form refs', () => {
            testContainer.innerHTML = `
                <form>
                    <input type="text" p-ref="username" />
                    <input type="email" p-ref="email" />
                    <input type="password" p-ref="password" />
                    <button type="submit" p-ref="submitBtn">Submit</button>
                </form>
            `;

            const formRefs = createRefs(testContainer);

            expect(formRefs.username).toBeInstanceOf(HTMLInputElement);
            expect(formRefs.email).toBeInstanceOf(HTMLInputElement);
            expect(formRefs.password).toBeInstanceOf(HTMLInputElement);
            expect(formRefs.submitBtn).toBeInstanceOf(HTMLButtonElement);

            (formRefs.username as HTMLInputElement).value = 'testuser';
            expect((formRefs.username as HTMLInputElement).value).toBe('testuser');
        });

        it('should resolve refs when partial attribute carries multiple whitespace-separated scopes', () => {
            testContainer.innerHTML = `
                <div class="slot-a" partial="sSelf sParent sLayout">
                    <button partial="sSelf sParent sLayout" p-ref="saveBtn">Save</button>
                </div>
                <div class="slot-b" partial="sSelf sParent sLayout">
                    <input type="text" partial="sSelf sParent sLayout" p-ref="titleInput" />
                </div>
            `;

            const slotA = testContainer.querySelector('.slot-a') as HTMLElement;
            const scopedRefs = createRefs(slotA);

            expect(scopedRefs.saveBtn).toBe(testContainer.querySelector('[p-ref="saveBtn"]'));
            expect(scopedRefs.titleInput).toBe(testContainer.querySelector('[p-ref="titleInput"]'));
        });

        it('should fall back to an ancestor partial scope when the current element has an empty partial attribute', () => {
            testContainer.innerHTML = `
                <div partial="outerScope">
                    <div class="inner" partial="   "></div>
                </div>
                <div partial="outerScope">
                    <button partial="outerScope" p-ref="siblingBtn">Click</button>
                </div>
            `;

            const inner = testContainer.querySelector('.inner') as HTMLElement;
            const scopedRefs = createRefs(inner);

            expect(scopedRefs.siblingBtn).toBe(testContainer.querySelector('button'));
        });

        it('should escape quotes, brackets, and backslashes in ref names and partial IDs', () => {
            const trickyPartial = 'scope"a[b]\\c';
            const trickyRef = 'btn"x[y]\\z';

            const root = document.createElement('div');
            root.setAttribute('partial', trickyPartial);
            const button = document.createElement('button');
            button.setAttribute('partial', trickyPartial);
            button.setAttribute('p-ref', trickyRef);
            root.appendChild(button);
            testContainer.appendChild(root);

            const scopedRefs = createRefs(root);
            expect(scopedRefs[trickyRef]).toBe(button);

            const originalCSS = globalThis.CSS;
            vi.stubGlobal('CSS', undefined);
            try {
                const fallbackRefs = createRefs(root);
                expect(fallbackRefs[trickyRef]).toBe(button);
            } finally {
                vi.stubGlobal('CSS', originalCSS);
            }
        });
    });
});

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
import { traceRuntime } from '../../../../shared/utils/debugTrace';
import { PPElement } from '@/element';
import { dom } from '@/vdom';
import type { VirtualNode } from '@/vdom';
import { makeReactive } from '@/reactivity';

vi.mock('@/core/PPFramework', () => ({
  PPFramework: { navigateTo: vi.fn() },
}));

class DebugCountComponent extends PPElement {
  public currentVDOM: VirtualNode | null = null;

  constructor() {
    super();
    this.init({ state: makeReactive({}, { scheduleRender: () => this.scheduleRender() }) });
  }

  override renderVDOM(): VirtualNode {
    return this.currentVDOM ?? dom.cmt('initial empty state', 'init-cmt');
  }

  public setAndRender(newVDOM: VirtualNode): void {
    this.currentVDOM = newVDOM;
    this.render();
  }
}
customElements.define('debug-count-component', DebugCountComponent);

describe('renderer DOM operation counts', () => {
  let host: HTMLElement;
  let component: DebugCountComponent;
  let countDOM: ReturnType<typeof vi.fn>;

  const countedKinds = (): string[] => countDOM.mock.calls.map(([kind]) => kind as string);

  beforeEach(() => {
    countDOM = vi.fn();
    traceRuntime.active = {
      isEnabled: () => true,
      recordSpan: vi.fn(),
      captureContext: () => undefined,
      withContext: <T>(_context: unknown, callback: () => T): T => callback(),
      mark: vi.fn(),
      countDOM,
      beginDOM: () => undefined,
    };
    host = document.createElement('div');
    document.body.appendChild(host);
    component = document.createElement('debug-count-component') as DebugCountComponent;
    host.appendChild(component);
  });

  afterEach(() => {
    delete traceRuntime.active;
    host.remove();
    vi.restoreAllMocks();
  });

  it('counts the live checked write of a p-model checkbox', () => {
    const checkbox = (checked: boolean, label: string): VirtualNode =>
      dom.el('label', 'row', {}, [
        dom.el('input', 'flag', { type: 'checkbox', '?checked': checked, _model: true }),
        dom.txt(label, 'label'),
      ]);
    const initial = checkbox(false, 'first');
    component.setAndRender(initial);
    const input = (initial.elm as HTMLElement).querySelector('input') as HTMLInputElement;
    input.click();
    countDOM.mockClear();

    component.setAndRender(checkbox(false, 'second'));

    expect(countedKinds()).toContain('checked');
    expect(countedKinds()).not.toContain('removeAttribute');
  });

  it('does not count a boolean attribute that is already in the wanted state', () => {
    const button = (disabled: boolean, label: string): VirtualNode =>
      dom.el('button', 'action', { '?disabled': disabled }, [dom.txt(label, 'label')]);
    component.setAndRender(button(true, 'first'));
    countDOM.mockClear();

    component.setAndRender(button(true, 'second'));

    expect(countedKinds()).not.toContain('setAttribute');
  });

  it('counts a form value write', () => {
    const field = (value: string): VirtualNode => dom.el('input', 'field', { value });
    const initial = field('first');
    component.setAndRender(initial);
    countDOM.mockClear();

    component.setAndRender(field('second'));

    expect((initial.elm as HTMLInputElement).value).toBe('second');
    expect(countedKinds()).toContain('value');
  });
});

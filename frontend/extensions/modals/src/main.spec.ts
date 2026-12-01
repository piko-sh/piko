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

type Helper = (element: HTMLElement, event: Event, ...args: string[]) => void;

interface FakePiko {
    helpers: Map<string, Helper>;
    open: ReturnType<typeof vi.fn>;
}

function installFakePiko(): FakePiko {
    const helpers = new Map<string, Helper>();
    const open = vi.fn(async () => undefined);
    (window as unknown as { piko: unknown }).piko = {
        ready: (callback: () => void) => callback(),
        registerHelper: (name: string, helper: Helper) => helpers.set(name, helper),
        getModuleConfig: () => null,
        hooks: { on: () => () => undefined },
        modal: { open },
    };
    return { helpers, open };
}

async function loadExtension(): Promise<FakePiko> {
    const fake = installFakePiko();
    vi.resetModules();
    await import('./main');
    await vi.waitFor(() => expect(fake.helpers.size).toBe(4));
    return fake;
}

function helper(fake: FakePiko, name: string): Helper {
    const found = fake.helpers.get(name);
    if (!found) {
        throw new Error(`helper ${name} is not registered`);
    }
    return found;
}

describe('modals extension', () => {
    let fake: FakePiko;

    beforeEach(async () => {
        vi.spyOn(console, 'debug').mockImplementation(() => {});
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        vi.spyOn(console, 'error').mockImplementation(() => {});
        fake = await loadExtension();
    });

    afterEach(() => {
        delete (window as unknown as { piko?: unknown }).piko;
        document.body.innerHTML = '';
        vi.restoreAllMocks();
    });

    it('opens the modal named by the trigger with showModal', () => {
        const trigger = document.createElement('button');
        trigger.dataset.modalSelector = '#edit';
        trigger.dataset.modalTitle = 'Edit';

        helper(fake, 'showModal')(trigger, new Event('click'));

        expect(fake.open).toHaveBeenCalledWith(expect.objectContaining({ selector: '#edit', title: 'Edit', triggerElement: trigger }));
    });

    it('does not open a modal when showModal has no selector', () => {
        helper(fake, 'showModal')(document.createElement('button'), new Event('click'));

        expect(fake.open).not.toHaveBeenCalled();
    });

    it.each([
        ['closeModal', 'close'],
        ['updateModal', 'update'],
    ])('%s calls %s on the named modal', (helperName, method) => {
        const call = vi.fn();
        const modal = Object.assign(document.createElement('div'), { [method]: call });
        modal.setAttribute('modal', 'edit');
        document.body.appendChild(modal);

        helper(fake, helperName)(document.body, new Event('click'), 'edit');

        expect(call).toHaveBeenCalledTimes(1);
    });

    it.each([
        ['closeModal', 'close'],
        ['updateModal', 'update'],
    ])('%s calls %s on the enclosing modal', (helperName, method) => {
        const call = vi.fn();
        const modal = Object.assign(document.createElement('div'), { [method]: call });
        modal.setAttribute('modal', 'edit');
        const trigger = document.createElement('button');
        modal.appendChild(trigger);
        document.body.appendChild(modal);

        helper(fake, helperName)(trigger, new Event('click'));

        expect(call).toHaveBeenCalledTimes(1);
    });

    it.each(['closeModal', 'updateModal'])('%s warns when there is no modal', (helperName) => {
        helper(fake, helperName)(document.body, new Event('click'), 'missing');
        helper(fake, helperName)(document.body, new Event('click'));

        expect(console.warn).toHaveBeenCalledTimes(2);
    });

    it.each(['closeModal', 'updateModal'])('%s reports a modal without the method', (helperName) => {
        const modal = document.createElement('div');
        modal.setAttribute('modal', 'edit');
        document.body.appendChild(modal);

        helper(fake, helperName)(document.body, new Event('click'), 'edit');

        expect(console.error).toHaveBeenCalledTimes(1);
    });

    it('reloads a partial through its reload method', () => {
        const partial = document.createElement('div') as HTMLElement & { reload?: () => void };
        partial.id = 'list';
        partial.reload = vi.fn();
        document.body.appendChild(partial);

        helper(fake, 'reloadPartial')(document.body, new Event('click'), '#list');

        expect(partial.reload).toHaveBeenCalledTimes(1);
    });

    it('dispatches pk-reload-partial for a server partial without a reload method', () => {
        const partial = document.createElement('div');
        partial.id = 'list';
        partial.setAttribute('partial', '');
        partial.setAttribute('src', '/partials/list');
        document.body.appendChild(partial);
        const listener = vi.fn();
        partial.addEventListener('pk-reload-partial', listener);

        helper(fake, 'reloadPartial')(document.body, new Event('click'), '#list');

        expect(listener).toHaveBeenCalledTimes(1);
    });

    it('reports reloadPartial calls it cannot carry out', () => {
        const plain = document.createElement('div');
        plain.id = 'plain';
        document.body.appendChild(plain);

        helper(fake, 'reloadPartial')(document.body, new Event('click'));
        helper(fake, 'reloadPartial')(document.body, new Event('click'), '#missing');
        helper(fake, 'reloadPartial')(document.body, new Event('click'), '#plain');

        expect(console.error).toHaveBeenCalledTimes(2);
        expect(console.warn).toHaveBeenCalledTimes(1);
    });
});

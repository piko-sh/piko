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
import { SHOW_TOAST_EVENT } from './toasts';

type Helper = (element: HTMLElement, event: Event, ...args: string[]) => void;

describe('toasts extension', () => {
    let helpers: Map<string, Helper>;

    beforeEach(async () => {
        vi.spyOn(console, 'debug').mockImplementation(() => {});
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        helpers = new Map<string, Helper>();
        (window as unknown as { piko: unknown }).piko = {
            ready: (callback: () => void) => callback(),
            registerHelper: (name: string, helper: Helper) => helpers.set(name, helper),
            getModuleConfig: () => ({ position: 'top-left' }),
        };
        vi.resetModules();
        await import('./main');
        await vi.waitFor(() => expect(helpers.has('showToast')).toBe(true));
    });

    afterEach(() => {
        delete (window as unknown as { piko?: unknown }).piko;
        document.body.innerHTML = '';
        vi.restoreAllMocks();
    });

    it('dispatches a cancelable pk-show-toast event from the showToast helper', () => {
        const listener = vi.fn((event: Event) => event.preventDefault());
        document.addEventListener(SHOW_TOAST_EVENT, listener);

        helpers.get('showToast')?.(document.body, new Event('click'), 'Saved', 'success', '3000');
        document.removeEventListener(SHOW_TOAST_EVENT, listener);

        const event = listener.mock.calls[0][0] as CustomEvent;
        expect(event.cancelable).toBe(true);
        expect(event.detail).toEqual({ message: 'Saved', variant: 'success', duration: 3000 });
    });

    it('warns instead of dispatching when the helper has no message', () => {
        const listener = vi.fn();
        document.addEventListener(SHOW_TOAST_EVENT, listener);

        helpers.get('showToast')?.(document.body, new Event('click'));
        document.removeEventListener(SHOW_TOAST_EVENT, listener);

        expect(listener).not.toHaveBeenCalled();
        expect(console.warn).toHaveBeenCalledWith('showToast helper called without a message.');
    });

    it('renders toasts in the configured position', async () => {
        helpers.get('showToast')?.(document.body, new Event('click'), 'Saved');
        await vi.waitFor(() => expect(document.querySelector('.piko-toast')).not.toBeNull());

        expect(document.querySelector<HTMLElement>('.piko-toast-container')?.dataset.position).toBe('top-left');
    });
});

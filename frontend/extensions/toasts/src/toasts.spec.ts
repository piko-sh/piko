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
import {
    buildToastDetail,
    DEFAULT_DURATION_MS,
    ensureToastStyles,
    installToasts,
    LEAVE_TRANSITION_MS,
    MAX_DURATION_MS,
    resolveDuration,
    resolveToastsConfig,
    SHOW_TOAST_EVENT,
    type ToastController,
} from './toasts';

async function dispatchToast(detail: Record<string, unknown>): Promise<CustomEvent> {
    const event = new CustomEvent(SHOW_TOAST_EVENT, { detail, cancelable: true });
    document.dispatchEvent(event);
    await Promise.resolve();
    return event;
}

function visibleToasts(): HTMLElement[] {
    return Array.from(document.querySelectorAll<HTMLElement>('.piko-toast:not(.piko-toast--leaving)'));
}

describe('resolveToastsConfig', () => {
    it('applies the defaults when no config is set', () => {
        expect(resolveToastsConfig(null)).toEqual({
            position: 'bottom-right',
            defaultDuration: DEFAULT_DURATION_MS,
            maxVisible: 5,
        });
    });

    it('accepts both centre spellings', () => {
        expect(resolveToastsConfig({ position: 'top-centre' }).position).toBe('top-centre');
        expect(resolveToastsConfig({ position: 'bottom-center' }).position).toBe('bottom-centre');
    });

    it('falls back on invalid values', () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const resolved = resolveToastsConfig({ position: 'middle', defaultDuration: -1, maxVisible: 0 });
        expect(resolved).toEqual({ position: 'bottom-right', defaultDuration: DEFAULT_DURATION_MS, maxVisible: 5 });
        expect(warn).toHaveBeenCalled();
        warn.mockRestore();
    });
});

describe('resolveToastsConfig limits', () => {
    it('caps the default duration at the longest timer delay', () => {
        expect(resolveToastsConfig({ defaultDuration: 1e12 }).defaultDuration).toBe(MAX_DURATION_MS);
    });
});

describe('ensureToastStyles', () => {
    it('falls back to a style element when the constructable stylesheet fails', () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const doc = document.implementation.createHTMLDocument('toasts');
        const script = doc.createElement('script');
        script.setAttribute('nonce', 'page-token');
        doc.head.appendChild(script);
        class FailingSheet {
            replaceSync(): void {
                throw new Error('blocked');
            }
        }
        Object.defineProperty(doc, 'defaultView', { value: { CSSStyleSheet: FailingSheet } });
        Object.defineProperty(doc, 'adoptedStyleSheets', { value: [], writable: true });

        ensureToastStyles(doc);
        ensureToastStyles(doc);

        const styles = doc.querySelectorAll('#piko-toast-styles');
        expect(styles).toHaveLength(1);
        expect(styles[0].getAttribute('nonce')).toBe('page-token');
        expect(warn).toHaveBeenCalledTimes(1);
        warn.mockRestore();
    });
});

describe('resolveDuration', () => {
    it('uses the default when the duration is missing or invalid', () => {
        expect(resolveDuration(undefined, 4000)).toBe(4000);
        expect(resolveDuration('abc', 4000)).toBe(4000);
        expect(resolveDuration(-5, 4000)).toBe(4000);
    });

    it('caps durations at the longest timer delay', () => {
        expect(resolveDuration(Number.MAX_SAFE_INTEGER, 4000)).toBe(MAX_DURATION_MS);
        expect(resolveDuration('99999999999', 4000)).toBe(MAX_DURATION_MS);
    });

    it('accepts numbers and numeric strings', () => {
        expect(resolveDuration(1500, 4000)).toBe(1500);
        expect(resolveDuration('2500', 4000)).toBe(2500);
        expect(resolveDuration(0, 4000)).toBe(0);
    });
});

describe('buildToastDetail', () => {
    it('returns null without a message', () => {
        expect(buildToastDetail([])).toBeNull();
        expect(buildToastDetail([''])).toBeNull();
    });

    it('leaves the duration out when not given', () => {
        expect(buildToastDetail(['Saved'])).toEqual({ message: 'Saved', variant: 'info' });
    });

    it('parses the duration from a string or number argument', () => {
        expect(buildToastDetail(['Saved', 'success', '3000'])).toEqual({ message: 'Saved', variant: 'success', duration: 3000 });
        expect(buildToastDetail(['Saved', 'success', 3000])).toEqual({ message: 'Saved', variant: 'success', duration: 3000 });
    });
});

describe('installToasts', () => {
    let controller: ToastController | null = null;

    beforeEach(() => {
        vi.useFakeTimers();
    });

    afterEach(() => {
        controller?.destroy();
        controller = null;
        vi.useRealTimers();
    });

    it('renders a toast for a pk-show-toast event in the configured position', async () => {
        controller = installToasts({ position: 'top-left' });
        await dispatchToast({ message: 'Customer saved', variant: 'success' });

        const container = document.querySelector<HTMLElement>('.piko-toast-container');
        expect(container).not.toBeNull();
        expect(container?.dataset.position).toBe('top-left');

        const toasts = visibleToasts();
        expect(toasts).toHaveLength(1);
        expect(toasts[0].dataset.variant).toBe('success');
        expect(toasts[0].querySelector('.piko-toast__message')?.textContent).toBe('Customer saved');
        expect(toasts[0].getAttribute('role')).toBe('status');
    });

    it('renders the message as text, not HTML', async () => {
        controller = installToasts(null);
        await dispatchToast({ message: '<img src=x onerror=alert(1)>' });

        expect(document.querySelector('.piko-toast img')).toBeNull();
        expect(visibleToasts()[0].textContent).toContain('<img');
    });

    it('marks errors as alerts', async () => {
        controller = installToasts(null);
        await dispatchToast({ message: 'Failed', variant: 'error' });

        expect(visibleToasts()[0].getAttribute('role')).toBe('alert');
    });

    it('adds the default styles once', async () => {
        controller = installToasts(null);
        await dispatchToast({ message: 'One' });
        await dispatchToast({ message: 'Two' });

        const styled = document.querySelectorAll('#piko-toast-styles').length
            + (document.adoptedStyleSheets?.length ?? 0);
        expect(styled).toBe(1);
    });

    it('dismisses after the configured default duration', async () => {
        controller = installToasts({ defaultDuration: 1000 });
        await dispatchToast({ message: 'Hello' });

        vi.advanceTimersByTime(999);
        expect(visibleToasts()).toHaveLength(1);

        vi.advanceTimersByTime(1);
        expect(visibleToasts()).toHaveLength(0);

        vi.advanceTimersByTime(LEAVE_TRANSITION_MS);
        expect(document.querySelectorAll('.piko-toast')).toHaveLength(0);
    });

    it('keeps a toast with a very long duration on screen', async () => {
        controller = installToasts(null);
        await dispatchToast({ message: 'Long', duration: Number.MAX_SAFE_INTEGER });

        vi.advanceTimersByTime(60_000);
        expect(visibleToasts()).toHaveLength(1);
    });

    it('lets a toast override the default duration', async () => {
        controller = installToasts({ defaultDuration: 1000 });
        await dispatchToast({ message: 'Hello', duration: 3000 });

        vi.advanceTimersByTime(2000);
        expect(visibleToasts()).toHaveLength(1);
        vi.advanceTimersByTime(1000);
        expect(visibleToasts()).toHaveLength(0);
    });

    it('keeps a toast with zero duration until it is dismissed', async () => {
        controller = installToasts({ defaultDuration: 1000 });
        await dispatchToast({ message: 'Sticky', duration: 0 });

        vi.advanceTimersByTime(60_000);
        expect(visibleToasts()).toHaveLength(1);

        visibleToasts()[0].querySelector<HTMLButtonElement>('.piko-toast__close')?.click();
        expect(visibleToasts()).toHaveLength(0);
    });

    it('dismisses the oldest toasts beyond the maximum visible count', async () => {
        controller = installToasts({ maxVisible: 2 });
        await dispatchToast({ message: 'One' });
        await dispatchToast({ message: 'Two' });
        await dispatchToast({ message: 'Three' });

        expect(visibleToasts().map((toast) => toast.textContent?.replace('×', ''))).toEqual(['Two', 'Three']);
    });

    it('does not render when a listener prevents the default', async () => {
        controller = installToasts(null);
        const ownRenderer = (event: Event): void => event.preventDefault();
        document.addEventListener(SHOW_TOAST_EVENT, ownRenderer);

        await dispatchToast({ message: 'Handled elsewhere' });
        document.removeEventListener(SHOW_TOAST_EVENT, ownRenderer);

        expect(document.querySelectorAll('.piko-toast')).toHaveLength(0);
    });

    it('ignores events without a message', async () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        controller = installToasts(null);
        await dispatchToast({});

        expect(document.querySelectorAll('.piko-toast')).toHaveLength(0);
        warn.mockRestore();
    });

    it('stops listening after destroy', async () => {
        controller = installToasts(null);
        controller.destroy();
        controller = null;

        await dispatchToast({ message: 'Ignored' });
        expect(document.querySelectorAll('.piko-toast')).toHaveLength(0);
    });
});

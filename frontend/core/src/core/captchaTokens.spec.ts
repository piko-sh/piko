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

import {afterEach, describe, expect, it, vi} from 'vitest';
import {DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS, refreshCaptchaToken, sendWithCaptchaToken} from '@/core/captchaTokens';

describe('refreshCaptchaToken', () => {
    afterEach(() => {
        delete window.__pikoCaptchaRefreshers;
        delete window.__pikoCaptchaRefreshTimeout;
        vi.useRealTimers();
        vi.restoreAllMocks();
    });

    it('returns the arguments unchanged when no refresher is registered', async () => {
        const args = [{_captcha_token: 'old'}];
        expect(await refreshCaptchaToken('contact.Submit', args)).toBe(args);
    });

    it('replaces the default token field with a token issued for the action', async () => {
        const refresher = vi.fn(async () => 'fresh');
        window.__pikoCaptchaRefreshers = [refresher];

        const result = await refreshCaptchaToken('contact.Submit', [{name: 'Ada', _captcha_token: 'old'}]);

        expect(refresher).toHaveBeenCalledWith('old', 'contact.Submit');
        expect(result).toEqual([{name: 'Ada', _captcha_token: 'fresh'}]);
    });

    it('uses the field named by the _captcha_field marker', async () => {
        window.__pikoCaptchaRefreshers = [async () => 'fresh'];

        const result = await refreshCaptchaToken('contact.Submit', [{_captcha_field: 'botCheck', botCheck: 'old'}]);

        expect(result).toEqual([{_captcha_field: 'botCheck', botCheck: 'fresh'}]);
    });

    it('tries the next refresher when one does not own the token', async () => {
        window.__pikoCaptchaRefreshers = [async () => null, async () => 'fresh'];

        const result = await refreshCaptchaToken('contact.Submit', [{_captcha_token: 'old'}]);

        expect(result).toEqual([{_captcha_token: 'fresh'}]);
    });

    it('keeps the existing token when the refresher fails', async () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        window.__pikoCaptchaRefreshers = [async () => {
            throw new Error('network');
        }];
        const args = [{_captcha_token: 'old'}];

        expect(await refreshCaptchaToken('contact.Submit', args)).toBe(args);
        warn.mockRestore();
    });

    it('skips arguments without a token', async () => {
        const refresher = vi.fn(async () => 'fresh');
        window.__pikoCaptchaRefreshers = [refresher];
        const args = [{name: 'Ada'}];

        expect(await refreshCaptchaToken('contact.Submit', args)).toBe(args);
        expect(refresher).not.toHaveBeenCalled();
    });

    it('keeps the existing token when the refresher throws synchronously', async () => {
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        window.__pikoCaptchaRefreshers = [(): Promise<string | null> => {
            throw new Error('not ready');
        }, async () => 'fresh'];

        const result = await refreshCaptchaToken('contact.Submit', [{_captcha_token: 'old'}]);

        expect(result).toEqual([{_captcha_token: 'fresh'}]);
    });

    it('keeps the existing token when the refresher never settles', async () => {
        vi.useFakeTimers();
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        window.__pikoCaptchaRefreshers = [() => new Promise<string | null>(() => {})];
        const args = [{_captcha_token: 'old'}];

        const pending = refreshCaptchaToken('contact.Submit', args);
        await vi.advanceTimersByTimeAsync(DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS);

        expect(await pending).toBe(args);
        expect(warn).toHaveBeenCalledOnce();
    });

    it('uses the refresh timeout set on the window', async () => {
        vi.useFakeTimers();
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        window.__pikoCaptchaRefreshTimeout = 50;
        window.__pikoCaptchaRefreshers = [() => new Promise<string | null>(() => {})];
        const args = [{_captcha_token: 'old'}];
        let settled = false;

        const pending = Promise.resolve(refreshCaptchaToken('contact.Submit', args)).then((result) => {
            settled = true;
            return result;
        });
        await vi.advanceTimersByTimeAsync(49);
        expect(settled).toBe(false);
        await vi.advanceTimersByTimeAsync(1);

        expect(await pending).toBe(args);
    });

    it('ignores a refresh timeout that is not a positive number', async () => {
        vi.useFakeTimers();
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        window.__pikoCaptchaRefreshTimeout = -1;
        window.__pikoCaptchaRefreshers = [() => new Promise<string | null>(() => {})];
        let settled = false;

        const pending = Promise.resolve(refreshCaptchaToken('contact.Submit', [{_captcha_token: 'old'}])).then(() => {
            settled = true;
        });
        await vi.advanceTimersByTimeAsync(DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS - 1);
        expect(settled).toBe(false);
        await vi.advanceTimersByTimeAsync(1);
        await pending;

        expect(settled).toBe(true);
    });

    it('stops refreshing when the signal aborts', async () => {
        const controller = new AbortController();
        const second = vi.fn(async () => 'fresh');
        window.__pikoCaptchaRefreshers = [() => new Promise<string | null>(() => {}), second];
        const args = [{_captcha_token: 'old'}];

        const pending = refreshCaptchaToken('contact.Submit', args, controller.signal);
        controller.abort();

        expect(await pending).toBe(args);
        expect(second).not.toHaveBeenCalled();
    });

    it('does not call a refresher when the signal has already aborted', async () => {
        const controller = new AbortController();
        controller.abort();
        const refresher = vi.fn(async () => 'fresh');
        window.__pikoCaptchaRefreshers = [refresher];
        const args = [{_captcha_token: 'old'}];

        expect(await refreshCaptchaToken('contact.Submit', args, controller.signal)).toBe(args);
        expect(refresher).not.toHaveBeenCalled();
    });

    it('wraps a refresher rejection that is not an Error', async () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        window.__pikoCaptchaRefreshers = [() => Promise.reject(new Error('boom')), async () => {
            throw 'plain';
        }];
        const args = [{_captcha_token: 'old'}];

        expect(await refreshCaptchaToken('contact.Submit', args)).toBe(args);
        expect(warn).toHaveBeenCalledTimes(2);
        expect(warn.mock.calls[1][1]).toBeInstanceOf(Error);
    });

    it('sends synchronously when no refresh is needed', () => {
        const send = vi.fn(async (args: unknown[]) => args);
        const args = [{name: 'Ada'}];

        void sendWithCaptchaToken('contact.Submit', args, undefined, send);

        expect(send).toHaveBeenCalledWith(args);
    });

    it('sends with the refreshed arguments once the refresh settles', async () => {
        window.__pikoCaptchaRefreshers = [async () => 'fresh'];
        const send = vi.fn(async (args: unknown[]) => args);

        const result = await sendWithCaptchaToken('contact.Submit', [{_captcha_token: 'old'}], undefined, send);

        expect(result).toEqual([{_captcha_token: 'fresh'}]);
    });
});

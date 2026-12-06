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

/**
 * DEFAULT_CAPTCHA_TOKEN_FIELD names the token field for a captcha without a custom name.
 */
export const DEFAULT_CAPTCHA_TOKEN_FIELD = '_captcha_token';

/** CAPTCHA_FIELD_MARKER names the argument that holds the custom captcha field name. */
export const CAPTCHA_FIELD_MARKER = '_captcha_field';

/**
 * DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS limits each token refresh in milliseconds by
 * default.
 */
export const DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS = 10_000;

/** MAX_TIMER_DELAY_MS is the longest delay JavaScript timers accept without overflow. */
const MAX_TIMER_DELAY_MS = 2_147_483_647;

/**
 * CaptchaTokenRefresher requests a token for a specific action. Providers register
 * refreshers in window.__pikoCaptchaRefreshers and return null for tokens they did not
 * issue.
 */
export type CaptchaTokenRefresher = (currentToken: string, actionName: string) => Promise<string | null>;

declare global {
    interface Window {
        /**
         * __pikoCaptchaRefreshers lists token refreshers registered by captcha providers.
         */
        __pikoCaptchaRefreshers?: CaptchaTokenRefresher[];
        /**
         * __pikoCaptchaRefreshTimeout limits each refresh attempt in milliseconds. A
         * timeout sends the existing token. The default is 10 seconds.
         */
        __pikoCaptchaRefreshTimeout?: number;
    }
}

/** LocatedCaptchaToken identifies the token and its field in the action arguments. */
interface LocatedCaptchaToken {
    /** data holds the argument object containing the token. */
    data: Record<string, unknown>;
    /** field names the token field. */
    field: string;
    /** token holds the current captcha token. */
    token: string;
}

/** RefreshOutcome distinguishes a provider result from a timeout or cancellation. */
type RefreshOutcome =
    | {status: 'settled'; token: string | null}
    | {status: 'expired'}
    | {status: 'aborted'};

/**
 * findCaptchaToken finds the captcha token in an action's arguments. The token sits in
 * the field named by the `_captcha_field` marker, or in `_captcha_token` when there is no
 * marker.
 *
 * @param args - The action arguments.
 * @returns The token and where it sits, or null when the arguments carry none.
 */
function findCaptchaToken(args: unknown[]): LocatedCaptchaToken | null {
    if (args.length !== 1 || typeof args[0] !== 'object' || args[0] === null || args[0] instanceof FormData) {
        return null;
    }
    const data = args[0] as Record<string, unknown>;
    const marker = data[CAPTCHA_FIELD_MARKER];
    const field = typeof marker === 'string' && marker !== '' ? marker : DEFAULT_CAPTCHA_TOKEN_FIELD;
    const token = data[field];
    if (typeof token !== 'string' || token === '') {
        return null;
    }
    return {data, field, token};
}

/**
 * captchaRefreshTimeout reads the refresh timeout from
 * `window.__pikoCaptchaRefreshTimeout`.
 *
 * @returns The configured timeout in milliseconds when it is a positive number, capped at
 * the longest timer delay, or DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS otherwise.
 */
function captchaRefreshTimeout(): number {
    const configured = window.__pikoCaptchaRefreshTimeout;
    if (typeof configured === 'number' && Number.isFinite(configured) && configured > 0) {
        return Math.min(configured, MAX_TIMER_DELAY_MS);
    }
    return DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS;
}

/**
 * raceRefresher waits for one refresher, giving up when the timeout runs out or the
 * signal aborts.
 *
 * A refresher that throws, synchronously or through its promise, rejects the result.
 *
 * @param refresher - The refresher to call.
 * @param located - The current token and where it sits.
 * @param actionName - The name of the action being called.
 * @param timeoutMilliseconds - How long the refresher has to settle.
 * @param signal - Aborts the wait when the request is cancelled or times out.
 * @returns How the refresher settled.
 */
function raceRefresher(
    refresher: CaptchaTokenRefresher,
    located: LocatedCaptchaToken,
    actionName: string,
    timeoutMilliseconds: number,
    signal: AbortSignal | undefined,
): Promise<RefreshOutcome> {
    return new Promise<RefreshOutcome>((resolve, reject) => {
        const finish = (): void => {
            clearTimeout(timer);
            signal?.removeEventListener('abort', onAbort);
        };
        const onAbort = (): void => {
            finish();
            resolve({status: 'aborted'});
        };
        const timer = setTimeout(() => {
            finish();
            resolve({status: 'expired'});
        }, timeoutMilliseconds);
        signal?.addEventListener('abort', onAbort, {once: true});

        const settle = async (): Promise<void> => {
            try {
                const token = await refresher(located.token, actionName);
                finish();
                resolve({status: 'settled', token});
            } catch (error) {
                finish();
                reject(error instanceof Error ? error : new Error(String(error)));
            }
        };
        void settle();
    });
}

/**
 * refreshCaptchaToken obtains a token bound to the action. It returns the original
 * arguments synchronously when there is no token or no refresher. A provider error lets
 * the next refresher try. A timeout or abort ends the refresh with the original
 * arguments.
 *
 * @param actionName - The name of the action being called.
 * @param args - The action arguments.
 * @param signal - Optional signal that stops the refresh when the request is aborted.
 * @returns The original arguments, or a promise for the arguments with a fresh token.
 */
export function refreshCaptchaToken(actionName: string, args: unknown[], signal?: AbortSignal): unknown[] | Promise<unknown[]> {
    const refreshers = typeof window === 'undefined' ? undefined : window.__pikoCaptchaRefreshers;
    if (!Array.isArray(refreshers) || refreshers.length === 0) {
        return args;
    }
    const located = findCaptchaToken(args);
    if (!located) {
        return args;
    }
    return replaceCaptchaToken(refreshers, actionName, args, located, signal);
}

/**
 * replaceCaptchaToken tries providers in registration order and uses the first nonempty
 * token. A successful refresh copies the argument object.
 *
 * @param refreshers - The registered token refreshers.
 * @param actionName - The name of the action being called.
 * @param args - The original action arguments.
 * @param located - The current token and where it sits.
 * @param signal - Optional signal that stops the refresh when the request is aborted.
 * @returns The arguments with a fresh token, or the original arguments.
 */
async function replaceCaptchaToken(
    refreshers: CaptchaTokenRefresher[],
    actionName: string,
    args: unknown[],
    located: LocatedCaptchaToken,
    signal: AbortSignal | undefined,
): Promise<unknown[]> {
    const timeoutMilliseconds = captchaRefreshTimeout();
    for (const refresher of refreshers) {
        if (signal?.aborted) {
            return args;
        }
        let outcome: RefreshOutcome;
        try {
            outcome = await raceRefresher(refresher, located, actionName, timeoutMilliseconds, signal);
        } catch (error) {
            console.warn('[piko] Captcha token refresh failed, sending the existing token.', error);
            continue;
        }
        if (outcome.status === 'aborted') {
            return args;
        }
        if (outcome.status === 'expired') {
            console.warn(`[piko] Captcha token refresh took longer than ${timeoutMilliseconds}ms, sending the existing token.`);
            return args;
        }
        if (typeof outcome.token === 'string' && outcome.token !== '') {
            return [{...located.data, [located.field]: outcome.token}];
        }
    }
    return args;
}

/**
 * sendWithCaptchaToken sends a request with the captcha token refreshed for the action.
 *
 * The request starts synchronously when the arguments need no refresh, and once the
 * refresh settles otherwise. A signal that aborts during the refresh rejects with its
 * reason instead of sending.
 *
 * @param actionName - The name of the action being called.
 * @param args - The action arguments.
 * @param signal - Optional signal that stops the refresh when the request is aborted.
 * @param send - Sends the request with the arguments to use.
 * @returns The result of the request.
 */
export function sendWithCaptchaToken<T>(
    actionName: string,
    args: unknown[],
    signal: AbortSignal | undefined,
    send: (preparedArgs: unknown[]) => Promise<T>,
): Promise<T> {
    const prepared = refreshCaptchaToken(actionName, args, signal);
    if (Array.isArray(prepared)) {
        return send(prepared);
    }
    return prepared.then((preparedArgs) => {
        signal?.throwIfAborted();
        return send(preparedArgs);
    });
}

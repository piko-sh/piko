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

import {debugSpan, debugRequest, debugContext, debugRun, debugBind} from '../../../shared/utils/debugTrace';
import {
    isActionDescriptor,
    createActionError,
    type ActionDescriptor,
    type ActionError,
    type RetryConfig,
    type RetryStreamConfig
} from '@/pk/action';
import {readSSEStream} from './SSEStreamReader';
import {getCSRFTokenFromMeta, getCSRFEphemeralFromMeta} from './CSRFUtils';
import {getGlobalHelperRegistry} from './PPFramework';
import {HookEvent, type HookManager} from '@/services/HookManager';
import type {FormStateManager} from '@/services/FormStateManager';
import {applyLoadingIndicator, removeLoadingIndicator} from '@/pk/loadingState';
import {runtimeVersionGate} from '@/core/RuntimeVersion';
import {ActionRepeatGuard, guardHoldMilliseconds} from '@/core/actionRepeatGuard';
import {sendWithCaptchaToken} from '@/core/captchaTokens';
import {ActionQueryEncodingError, buildQueryURL, marshalActionArgs} from '@/core/actionArguments';

/**
 * Holds data for a helper call from server response.
 */
interface HelperCall {
    /** The name of the helper to execute. */
    name: string;
    /** Optional arguments to pass to the helper. */
    args?: unknown[];
}

/**
 * Holds response data from an action endpoint.
 */
interface ActionResponseData {
    /** HTTP status code from the server. */
    status?: number;
    /** Success or error message from the server. */
    message?: string;
    /** Error message when the action fails. */
    error?: string;
    /** code carries the server's machine-readable error code. */
    code?: string;
    /** Validation errors keyed by field name. */
    errors?: Record<string, string | string[]>;
    /** Response payload data. */
    data?: unknown;
    /** Client-side helpers to execute after action completes. */
    _helpers?: HelperCall[];
}

/**
 * Function type for a global error handler invoked on every action error.
 */
export type GlobalActionErrorHandler = (
    error: ActionError,
    descriptor: ActionDescriptor
) => void;

/** HTTP status code for unprocessable entity (validation errors). */
const HTTP_STATUS_UNPROCESSABLE = 422;

/** HTTP_STATUS_BAD_REQUEST identifies requests the client cannot encode as specified. */
const HTTP_STATUS_BAD_REQUEST = 400;

/** HTTP_STATUS_NO_CONTENT identifies successful responses with no body. */
const HTTP_STATUS_NO_CONTENT = 204;

/**
 * INVALID_ARGUMENTS_CODE identifies arguments that a GET or HEAD request cannot carry.
 */
const INVALID_ARGUMENTS_CODE = 'invalid_arguments';

/** HTTP status code for forbidden (CSRF errors). */
const HTTP_STATUS_FORBIDDEN = 403;

/** CSRF error code indicating an expired token. */
const CSRF_ERROR_EXPIRED = 'csrf_expired';

/** CSRF error code indicating an invalid token. */
const CSRF_ERROR_INVALID = 'csrf_invalid';

/** Default base delay between retries in milliseconds. */
const DEFAULT_RETRY_BASE_DELAY = 1000;

/** Maximum retry delay in milliseconds (cap for exponential backoff). */
const MAX_RETRY_DELAY = 30000;

/** Default SSE reconnect base delay in milliseconds. */
const DEFAULT_SSE_RECONNECT_DELAY = 3000;

/** Maximum SSE reconnect delay in milliseconds. */
const MAX_SSE_RECONNECT_DELAY = 30000;

/** HTTP status code for request timeout. */
const HTTP_STATUS_TIMEOUT = 408;

/** HTTP status code for "too early" (RFC 8470). */
const HTTP_STATUS_TOO_EARLY = 425;

/** HTTP status code for rate limiting. */
const HTTP_STATUS_TOO_MANY_REQUESTS = 429;

/** Minimum HTTP status code for server errors. */
const HTTP_STATUS_SERVER_ERROR = 500;

/** HTTP status code for bad gateway. */
const HTTP_STATUS_BAD_GATEWAY = 502;

/** HTTP status code for service unavailable. */
const HTTP_STATUS_SERVICE_UNAVAILABLE = 503;

/** HTTP status code for gateway timeout. */
const HTTP_STATUS_GATEWAY_TIMEOUT = 504;

/** HTTP status code for success (default). */
const HTTP_STATUS_OK = 200;

/**
 * HTTP statuses treated as transient for an SSE stream: request timeout,
 * too-early, rate limiting, and the common 5xx server/proxy errors. A long-lived
 * stream reconnects on these rather than dying on a momentary blip.
 */
const DEFAULT_SSE_RETRYABLE_STATUSES: readonly number[] = [
    HTTP_STATUS_TIMEOUT,
    HTTP_STATUS_TOO_EARLY,
    HTTP_STATUS_TOO_MANY_REQUESTS,
    HTTP_STATUS_SERVER_ERROR,
    HTTP_STATUS_BAD_GATEWAY,
    HTTP_STATUS_SERVICE_UNAVAILABLE,
    HTTP_STATUS_GATEWAY_TIMEOUT
];

/** Radix for random string generation (base 36 = 0-9 + a-z). */
const RANDOM_STRING_RADIX = 36;

/** Slice start index for random string generation. */
const RANDOM_STRING_SLICE_START = 2;

/** Slice end index for random string generation. */
const RANDOM_STRING_SLICE_END = 9;

/** Debounce timers keyed by action name and element. */
const debounceTimers = new Map<string, ReturnType<typeof setTimeout>>();

/** Ignores a repeat of an action from the same element while it is in flight. */
const repeatGuard = new ActionRepeatGuard();

/** Global error handler, if registered. */
let globalErrorHandler: GlobalActionErrorHandler | null = null;

/** Optional HookManager for analytics events. */
let hookManager: HookManager | null = null;

/** Optional FormStateManager for dirty-state tracking. */
let formStateManager: FormStateManager | null = null;

/**
 * Registers optional dependencies for the ActionExecutor.
 *
 * Called from PPFramework.init() after services are created.
 *
 * @param deps - The dependencies to register.
 */
export function setActionExecutorDependencies(deps: {
    hookManager?: HookManager;
    formStateManager?: FormStateManager;
}): void {
    if (deps.hookManager) { hookManager = deps.hookManager; }
    if (deps.formStateManager) { formStateManager = deps.formStateManager; }
}

/** A pair of CSRF tokens for an action request; either may be absent. */
interface CSRFTokens {
    /** CSRF action token, or null when unavailable. */
    actionToken: string | null;
    /** CSRF ephemeral token, or null when unavailable. */
    ephemeralToken: string | null;
}

/**
 * Resolves CSRF tokens, checking element data attributes first, then meta tags.
 *
 * Element-level tokens take precedence because partials may have fresher
 * tokens than the page-level meta tags after a partial refresh.
 *
 * @param element - Optional element to check for data-attribute tokens.
 * @returns The action token and ephemeral token.
 */
function getCSRFTokens(element?: HTMLElement): CSRFTokens {
    const actionToken = element?.getAttribute('data-csrf-action-token')
        ?? getCSRFTokenFromMeta();
    const ephemeralToken = element?.getAttribute('data-csrf-ephemeral-token')
        ?? getCSRFEphemeralFromMeta();
    return {actionToken, ephemeralToken};
}

/**
 * Checks if a response indicates a CSRF error requiring recovery.
 *
 * @param status - The HTTP status code.
 * @param responseData - The parsed response data.
 * @returns True if the response is a CSRF error.
 */
function isCSRFError(status: number, responseData: ActionResponseData): boolean {
    return status === HTTP_STATUS_FORBIDDEN &&
        (responseData.error === CSRF_ERROR_EXPIRED || responseData.error === CSRF_ERROR_INVALID);
}

/**
 * Attempts CSRF recovery by refreshing the partial and retrying.
 *
 * For csrf_invalid, reloads the page. For csrf_expired, finds the closest
 * partial, dispatches a refresh event, then retries the action with fresh tokens.
 *
 * @param responseData - The parsed response data containing the error code.
 * @param element - The element that triggered the action.
 * @param retryAction - Callback to retry the action after recovery.
 * @returns True if recovery was initiated.
 */
function attemptCSRFRecovery(
    responseData: ActionResponseData,
    element: HTMLElement,
    retryAction: () => void
): boolean {
    if (responseData.error === CSRF_ERROR_INVALID) {
        window.location.reload();
        return true;
    }

    const partial = element.closest('[partial_src]') as HTMLElement | null;
    if (partial) {
        partial.dispatchEvent(new CustomEvent('refresh-partial', {
            bubbles: false,
            detail: {
                afterMorph: () => {
                    const refreshedEl = partial.querySelector('[data-csrf-action-token]') as HTMLElement | null;
                    if (refreshedEl) {
                        retryAction();
                    } else {
                        console.error('[ActionExecutor] Could not find element with CSRF token after partial refresh');
                    }
                }
            }
        }));
        return true;
    }

    window.location.reload();
    return true;
}

/**
 * Validates a form using HTML5 constraint validation before submission.
 *
 * Matches native browser behaviour by skipping validation when:
 * - The form has the `novalidate` attribute ({@link https://developer.mozilla.org/en-US/docs/Web/HTML/Element/form#novalidate form.noValidate})
 * - The submitter has the `formnovalidate` attribute ({@link https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Attributes/formnovalidate submitter.formNoValidate})
 *
 * @param element - The element whose closest form to validate.
 * @param event - The originating event, used to check the submitter's formnovalidate.
 * @returns True if validation passes or no form is found, false to abort.
 */
function validateForm(element: HTMLElement, event?: Event): boolean {
    const form = element.closest('form') as HTMLFormElement | null;
    if (!form) { return true; }

    if (form.noValidate) { return true; }

    const submitter = (event as SubmitEvent | undefined)?.submitter as HTMLButtonElement | null;
    if (submitter?.formNoValidate) { return true; }

    return form.reportValidity();
}

/**
 * Clears previous server validation error attributes from form fields.
 *
 * @param form - The form element to clear errors from.
 */
function clearPreviousErrors(form: HTMLElement): void {
    form.querySelectorAll<HTMLElement>('[error]').forEach(el => {
        el.removeAttribute('error');
    });
}

/**
 * Applies server validation errors to matching form fields.
 *
 * Sets an `error` attribute on each field with the concatenated error messages.
 *
 * @param form - The form element containing the fields.
 * @param errors - Validation errors keyed by field name.
 */
function applyServerErrors(form: HTMLElement, errors: Record<string, string | string[]>): void {
    clearPreviousErrors(form);

    for (const [fieldName, messages] of Object.entries(errors)) {
        const errorMessage = Array.isArray(messages) ? messages.join(', ') : String(messages);
        const fields = form.querySelectorAll<HTMLElement>(`[name="${fieldName}"]`);

        if (fields.length > 0) {
            fields.forEach(field => {
                field.setAttribute('error', errorMessage);
            });
        }
    }
}

/**
 * Registers a global error handler for all action errors.
 *
 * This handler is called for every action error, regardless of whether
 * the action has its own onError callback. Useful for analytics, logging,
 * or global error UI.
 *
 * @param handler - The error handler function.
 * @returns A function to unregister the handler.
 */
export function onActionError(handler: GlobalActionErrorHandler): () => void {
    globalErrorHandler = handler;
    return () => {
        if (globalErrorHandler === handler) {
            globalErrorHandler = null;
        }
    };
}

/**
 * Clears the global error handler.
 */
export function clearGlobalErrorHandler(): void {
    globalErrorHandler = null;
}

/**
 * Shows loading state on target element(s).
 *
 * @param target - The loading target: true for triggering element, string for CSS selector, or HTMLElement.
 * @param element - The triggering element used when target is true.
 */
function showLoading(target: string | HTMLElement | boolean, element: HTMLElement): void {
    if (target === true) {
        applyLoadingIndicator(element);
    } else if (typeof target === 'string') {
        const el = document.querySelector<HTMLElement>(target);
        if (el) {
            applyLoadingIndicator(el);
        }
    } else if (target instanceof HTMLElement) {
        applyLoadingIndicator(target);
    }
}

/**
 * Hides loading state from target element(s).
 *
 * @param target - The loading target: true for triggering element, string for CSS selector, or HTMLElement.
 * @param element - The triggering element used when target is true.
 */
function hideLoading(target: string | HTMLElement | boolean, element: HTMLElement): void {
    if (target === true) {
        removeLoadingIndicator(element);
    } else if (typeof target === 'string') {
        const el = document.querySelector<HTMLElement>(target);
        if (el) {
            removeLoadingIndicator(el);
        }
    } else if (target instanceof HTMLElement) {
        removeLoadingIndicator(target);
    }
}

/**
 * Calculates the delay for a retry attempt using linear or exponential backoff.
 *
 * @param attempt - Current attempt number (0-based).
 * @param config - Retry configuration.
 * @returns Delay in milliseconds.
 */
function calculateRetryDelay(attempt: number, config: RetryConfig): number {
    const backoff = config.backoff ?? 'exponential';

    if (backoff === 'linear') {
        return Math.min(DEFAULT_RETRY_BASE_DELAY * (attempt + 1), MAX_RETRY_DELAY);
    }

    return Math.min(DEFAULT_RETRY_BASE_DELAY * Math.pow(2, attempt), MAX_RETRY_DELAY);
}

/**
 * Waits for the specified delay.
 *
 * @param ms - The delay duration in milliseconds.
 * @returns A promise that resolves after the delay.
 */
function delay(ms: number): Promise<void> {
    return new Promise(resolve => setTimeout(resolve, ms));
}

/**
 * Executes a server action with retry support.
 *
 * @param actionName - The action name to execute.
 * @param args - Arguments to pass to the action.
 * @param method - HTTP method to use.
 * @param actionToken - CSRF action token for the request.
 * @param ephemeralToken - CSRF ephemeral token for the request.
 * @param retryConfig - Optional retry configuration.
 * @param options - Optional timeout and abort signal.
 * @returns The response data from the server.
 */
async function executeWithRetry(
    actionName: string,
    args: unknown[],
    method: string,
    actionToken: string | null,
    ephemeralToken: string | null,
    retryConfig?: RetryConfig,
    options?: ExecuteOptions
): Promise<unknown> {
    const maxAttempts = retryConfig?.attempts ?? 1;
    let lastError: ActionError | null = null;

    for (let attempt = 0; attempt < maxAttempts; attempt++) {
        try {
            return await executeServerAction(actionName, args, method, actionToken, ephemeralToken, options);
        } catch (error) {
            if (error instanceof Error && !('status' in error)) {
                lastError = createActionError(0, error.message);
            } else {
                lastError = error as ActionError;
            }

            const isTimeout = lastError.status === HTTP_STATUS_TIMEOUT;
            const isCancelled = lastError.status === 0 && lastError.message === 'Request cancelled';
            const isRetryable = (lastError.status === 0 || lastError.status >= HTTP_STATUS_SERVER_ERROR || isTimeout) && !isCancelled;

            if (!isRetryable || attempt >= maxAttempts - 1) {
                throw lastError;
            }

            const retryDelay = calculateRetryDelay(attempt, retryConfig ?? {attempts: maxAttempts});
            await delay(retryDelay);
        }
    }

    throw lastError;
}

/**
 * Holds options for server action execution.
 */
interface ExecuteOptions {
    /** Request timeout in milliseconds. */
    timeout?: number;
    /** AbortSignal for external cancellation. */
    signal?: AbortSignal;
}

/**
 * Marshal action arguments and the ephemeral token into a request body.
 *
 * Detect File/Blob values and return FormData when files are present,
 * otherwise return a JSON string with the appropriate Content-Type header.
 *
 * @param args - The action arguments to marshal.
 * @param ephemeralToken - The CSRF ephemeral token to include.
 * @returns An object containing the body and any extra headers.
 */
function buildActionBody(
    args: unknown[],
    ephemeralToken: string | null
): {body: BodyInit; headers: HeadersInit} {
    const headers: HeadersInit = {};
    const bodyData: Record<string, unknown> = marshalActionArgs(args);

    if (ephemeralToken) {
        bodyData['_csrf_ephemeral_token'] = ephemeralToken;
    }

    const hasFiles = Object.values(bodyData).some(
        v => v instanceof File || v instanceof Blob
    );

    if (hasFiles) {
        const formData = new FormData();
        for (const [key, value] of Object.entries(bodyData)) {
            if (value instanceof File) {
                formData.append(key, value, value.name);
            } else if (value instanceof Blob) {
                formData.append(key, value);
            } else if (value !== undefined && value !== null) {
                formData.append(key, String(value));
            }
        }
        return {body: formData, headers};
    }

    headers['Content-Type'] = 'application/json';
    return {body: JSON.stringify(bodyData), headers};
}

/** BODILESS_METHODS lists the methods that send action arguments in the query string. */
const BODILESS_METHODS = new Set(['GET', 'HEAD']);

/**
 * methodCarriesBody reports whether an HTTP method sends its action arguments in a
 * request body.
 *
 * @param method - The HTTP method.
 * @returns False for GET and HEAD, whose arguments travel in the query string.
 */
export function methodCarriesBody(method: string): boolean {
    return !BODILESS_METHODS.has(method.toUpperCase());
}

/**
 * buildActionRequest prepares an action request and puts GET and HEAD arguments and the
 * ephemeral token in the URL.
 *
 * @param actionName - The action name.
 * @param args - The action arguments.
 * @param method - The HTTP method.
 * @param ephemeralToken - The CSRF ephemeral token to include.
 * @returns The request URL, the body (undefined for GET and HEAD) and any extra headers.
 * @throws ActionQueryEncodingError when GET or HEAD arguments cannot go in a query
 * string.
 */
function buildActionRequest(
    actionName: string,
    args: unknown[],
    method: string,
    ephemeralToken: string | null
): {url: string; body: BodyInit | undefined; headers: HeadersInit} {
    const url = `/_piko/actions/${actionName}`;

    if (methodCarriesBody(method)) {
        return {url, ...buildActionBody(args, ephemeralToken)};
    }

    return {url: buildQueryURL(actionName, url, args, ephemeralToken), body: undefined, headers: {}};
}

/**
 * Create an AbortController linked to an optional external signal and timeout.
 *
 * @param options - The execution options containing a signal and timeout.
 * @returns An object containing the controller and timeout identifier.
 */
function createRequestAbortController(options?: ExecuteOptions): {
    controller: AbortController;
    timeoutId: ReturnType<typeof setTimeout> | undefined;
} {
    const controller = new AbortController();
    let timeoutId: ReturnType<typeof setTimeout> | undefined;

    if (options?.signal) {
        if (options.signal.aborted) {
            controller.abort();
        } else {
            options.signal.addEventListener('abort', () => controller.abort());
        }
    }

    if (options?.timeout && options.timeout > 0) {
        timeoutId = setTimeout(() => controller.abort(), options.timeout);
    }

    return {controller, timeoutId};
}

/**
 * responseHasNoBody recognises HEAD and 204 responses.
 *
 * @param response - The fetch Response.
 * @param method - The HTTP method of the request.
 * @returns True when the response has no body.
 */
function responseHasNoBody(response: Response, method: string): boolean {
    return method.toUpperCase() === 'HEAD' || response.status === HTTP_STATUS_NO_CONTENT;
}

/**
 * failedResponseError builds an ActionError from an unsuccessful HTTP response. Its data
 * comes from the first non-null response field among `error`, `code` and `data`.
 *
 * @param status - The HTTP status of the response.
 * @param responseData - The parsed response body, or an empty object when there is none.
 * @returns The action error.
 */
function failedResponseError(status: number, responseData: ActionResponseData): ActionError {
    return createActionError(
        status,
        responseData.message ?? responseData.error ?? `Action failed with status ${status}`,
        status === HTTP_STATUS_UNPROCESSABLE ? responseData.errors : undefined,
        responseData.error ?? responseData.code ?? responseData.data,
        responseData._helpers
    );
}

/**
 * parseActionResponse reads an action response as JSON. Successful HEAD and 204 responses
 * return only their status.
 *
 * @param response - The fetch Response to parse.
 * @param method - The HTTP method of the request.
 * @returns The parsed action response data.
 * @throws ActionError when the status indicates a failure or the body is invalid JSON.
 */
async function parseActionResponse(response: Response, method: string): Promise<ActionResponseData> {
    if (responseHasNoBody(response, method)) {
        if (!response.ok) {
            throw failedResponseError(response.status, {});
        }
        return {status: response.status};
    }

    let responseData: ActionResponseData;
    try {
        responseData = (await response.json()) as ActionResponseData;
    } catch {
        throw createActionError(
            response.status,
            'Failed to parse server response',
            undefined,
            undefined
        );
    }

    if (!response.ok) {
        throw failedResponseError(response.status, responseData);
    }

    return responseData;
}

/**
 * isAbortError recognises AbortError by name across JavaScript realms.
 *
 * @param error - The caught error.
 * @returns True when the error is named AbortError.
 */
function isAbortError(error: unknown): boolean {
    return typeof error === 'object' && error !== null && (error as {name?: unknown}).name === 'AbortError';
}

/**
 * rethrowAsActionError translates aborts, query encoding errors and network errors into
 * ActionError and rethrows other failures unchanged. An abort becomes a timeout or
 * cancellation, an encoding error receives status 400 and a network error receives status
 * 0.
 *
 * @param error - The caught error.
 * @param options - Optional execute options for timeout detection.
 * @throws ActionError for a recognised failure, or the original error otherwise.
 */
function rethrowAsActionError(error: unknown, options?: ExecuteOptions): never {
    if (isAbortError(error)) {
        const isTimeout = options?.timeout && !options.signal?.aborted;
        throw createActionError(
            isTimeout ? HTTP_STATUS_TIMEOUT : 0,
            isTimeout ? 'Request timeout' : 'Request cancelled'
        );
    }
    if (error instanceof ActionQueryEncodingError) {
        throw createActionError(HTTP_STATUS_BAD_REQUEST, error.message, undefined, INVALID_ARGUMENTS_CODE);
    }
    if (error instanceof TypeError) {
        throw createActionError(0, error.message);
    }
    throw error;
}

/**
 * Execute a server action via fetch.
 *
 * @param actionName - The action name to execute.
 * @param args - The arguments to pass to the action.
 * @param method - The HTTP method to use.
 * @param actionToken - The CSRF action token for the request.
 * @param ephemeralToken - The CSRF ephemeral token for the request.
 * @param options - Optional timeout and abort signal.
 * @returns The response data from the server.
 */
async function executeServerAction(
    actionName: string,
    args: unknown[],
    method: string,
    actionToken: string | null,
    ephemeralToken: string | null,
    options?: ExecuteOptions
): Promise<unknown> {
    const {controller, timeoutId} = createRequestAbortController(options);
    const actionSpan = debugSpan('action.request', actionName);

    try {
        return await sendWithCaptchaToken(actionName, args, controller.signal, async (preparedArgs) => {
            const {url, body, headers} = buildActionRequest(actionName, preparedArgs, method, ephemeralToken);

            if (actionToken) {
                (headers as Record<string, string>)['X-CSRF-Action-Token'] = actionToken;
            }

            const response = await fetch(url, {
                method,
                headers: debugRequest(url, headers),
                credentials: 'same-origin',
                body,
                signal: controller.signal
            });
            runtimeVersionGate.observe(response.headers);

            return parseActionResponse(response, method);
        });
    } catch (error) {
        if (isAbortError(error) || error instanceof ActionQueryEncodingError) {
            return rethrowAsActionError(error, options);
        }
        throw error;
    } finally {
        actionSpan?.();
        if (timeoutId) {
            clearTimeout(timeoutId);
        }
    }
}

/**
 * Generates a unique key for debouncing based on action and element.
 *
 * @param actionName - The action name.
 * @param element - The element triggering the action.
 * @returns A unique key combining action name and element identifier.
 */
function getDebounceKey(actionName: string, element: HTMLElement): string {
    element.dataset.ppActionId ??= `action-${Date.now()}-${Math.random().toString(RANDOM_STRING_RADIX).slice(RANDOM_STRING_SLICE_START, RANDOM_STRING_SLICE_END)}`;
    return `${actionName}:${element.dataset.ppActionId}`;
}

/**
 * Clears any pending debounced action for the given key.
 *
 * @param key - The debounce key to clear.
 */
function clearDebounce(key: string): void {
    const timer = debounceTimers.get(key);
    if (timer) {
        clearTimeout(timer);
        debounceTimers.delete(key);
    }
}

/**
 * Clears all debounce timers.
 */
export function clearAllDebounceTimers(): void {
    for (const timer of debounceTimers.values()) {
        clearTimeout(timer);
    }
    debounceTimers.clear();
}

/**
 * Executes helpers from the response, awaiting any that return promises.
 *
 * @param helpers - The helper calls to execute.
 * @param element - The element context for helper execution.
 * @param event - Optional event that triggered the action.
 */
async function executeHelpers(
    helpers: HelperCall[],
    element: HTMLElement,
    event?: Event
): Promise<void> {
    const helperRegistry = getGlobalHelperRegistry();

    const errors: Error[] = [];

    for (const helper of helpers) {
        try {
            const args = (helper.args ?? []).map(a => String(a));
            await helperRegistry.execute(helper.name, element, event as Event, args);
        } catch (error) {
            console.error(`[ActionExecutor] Helper "${helper.name}" failed:`, error);
            errors.push(error as Error);
        }
    }

    if (errors.length > 0) {
        throw new AggregateError(errors, `${errors.length} helper(s) failed`);
    }
}

/**
 * Handles the success callback and any chained action.
 *
 * @param descriptor - The action descriptor containing the callback.
 * @param response - The response data from the server.
 * @param element - The element context for chained actions.
 * @param event - Optional event that triggered the action.
 */
async function invokeSuccessCallback(
    descriptor: ActionDescriptor,
    response: ActionResponseData,
    element: HTMLElement,
    event?: Event
): Promise<void> {
    if (!descriptor.onSuccess) {
        return;
    }

    try {
        const data = response.data ?? response;
        const next = descriptor.onSuccess(data);

        if (isActionDescriptor(next)) {
            await scheduleAction(next, element, event, executeAction);
        }
    } catch (error) {
        console.error('[ActionExecutor] onSuccess callback failed:', error);
        throw error;
    }
}

/**
 * Validate the enclosing form and emit the ACTION_START hook.
 *
 * Clear previous validation errors, run HTML5 validation, and emit
 * an ACTION_COMPLETE hook with validationFailed when the form is invalid.
 *
 * @param descriptor - The action descriptor being executed.
 * @param element - The element triggering the action.
 * @param form - The enclosing form element, or null if none.
 * @param actionStartTime - The timestamp when the action started.
 * @param event - The originating event, forwarded to validateForm for formnovalidate support.
 * @returns False if validation failed and the caller should abort.
 */
function validateAndEmitStart(
    descriptor: ActionDescriptor,
    element: HTMLElement,
    form: HTMLFormElement | null,
    actionStartTime: number,
    event?: Event
): boolean {
    if (form) {
        clearPreviousErrors(form);
        if (!validateForm(element, event)) {
            hookManager?.emit(HookEvent.ACTION_COMPLETE, {
                action: descriptor.action,
                method: descriptor.method ?? 'POST',
                elementTag: element.tagName.toLowerCase(),
                success: false,
                statusCode: 0,
                duration: Date.now() - actionStartTime,
                timestamp: Date.now(),
                validationFailed: true
            });
            return false;
        }
    }

    hookManager?.emit(HookEvent.ACTION_START, {
        action: descriptor.action,
        method: descriptor.method ?? 'POST',
        elementTag: element.tagName.toLowerCase(),
        timestamp: actionStartTime
    });

    return true;
}

/**
 * Dispatch the server request using SSE or standard HTTP transport.
 *
 * Choose SSE transport when the descriptor has an onProgress callback,
 * with optional retry-stream support. Otherwise, fall back to the standard
 * fetch-with-retry path.
 *
 * @param descriptor - The action descriptor containing transport options.
 * @param element - The element triggering the action.
 * @returns The action response data from the server.
 */
async function executeServerRequest(
    descriptor: ActionDescriptor,
    element: HTMLElement
): Promise<ActionResponseData> {
    const {actionToken, ephemeralToken} = getCSRFTokens(element);

    if (descriptor.onProgress) {
        const sseOptions: ExecuteOptions = {timeout: descriptor.timeout, signal: descriptor.signal};
        let data: unknown;

        if (descriptor.retryStream) {
            data = await executeServerActionSSEWithRetry({
                actionName: descriptor.action,
                args: descriptor.args ?? [],
                method: descriptor.method ?? 'POST',
                actionToken,
                ephemeralToken,
                onProgress: descriptor.onProgress,
                retryConfig: descriptor.retryStream,
                options: sseOptions,
                refreshTokens: () => getCSRFTokens(element)
            });
        } else {
            data = await executeServerActionSSE({
                actionName: descriptor.action,
                args: descriptor.args ?? [],
                method: descriptor.method ?? 'POST',
                actionToken,
                ephemeralToken,
                onProgress: descriptor.onProgress,
                options: sseOptions
            });
        }

        return {data, status: HTTP_STATUS_OK};
    }

    return await executeWithRetry(
        descriptor.action,
        descriptor.args ?? [],
        descriptor.method ?? 'POST',
        actionToken,
        ephemeralToken,
        descriptor.retry,
        {timeout: descriptor.timeout, signal: descriptor.signal}
    ) as ActionResponseData;
}

/**
 * Handle a successful action response.
 *
 * Execute server-response helpers, mark the form clean, emit the
 * ACTION_COMPLETE hook, and invoke the success callback.
 *
 * @param descriptor - The action descriptor containing callbacks.
 * @param response - The action response data from the server.
 * @param element - The element that triggered the action.
 * @param event - The original event, or undefined.
 * @param form - The enclosing form element, or null if none.
 * @param actionStartTime - The timestamp when the action started.
 */
async function handleActionSuccess(
    descriptor: ActionDescriptor,
    response: ActionResponseData,
    element: HTMLElement,
    event: Event | undefined,
    form: HTMLFormElement | null,
    actionStartTime: number
): Promise<void> {
    const context = debugContext();
    if (!descriptor.shouldSuppressHelpers && response._helpers && response._helpers.length > 0) {
        await executeHelpers(response._helpers, element, event);
    }

    if (form && formStateManager) {
        formStateManager.markFormClean(form);
    }

    hookManager?.emit(HookEvent.ACTION_COMPLETE, {
        action: descriptor.action,
        method: descriptor.method ?? 'POST',
        elementTag: element.tagName.toLowerCase(),
        success: true,
        statusCode: response.status ?? HTTP_STATUS_OK,
        duration: Date.now() - actionStartTime,
        timestamp: Date.now()
    });

    await debugRun(context, () => invokeSuccessCallback(descriptor, response, element, event));
}

/**
 * Invokes the global and descriptor-level error handlers for a failed action.
 *
 * @param actionError - The normalised action error.
 * @param descriptor - The action descriptor containing the onError callback.
 * @param rawError - The original caught error for fallback logging.
 */
function invokeErrorHandlers(actionError: ActionError, descriptor: ActionDescriptor, rawError: unknown): void {
    if (globalErrorHandler) {
        try {
            globalErrorHandler(actionError, descriptor);
        } catch (handlerError) {
            console.error('[ActionExecutor] Global error handler failed:', handlerError);
        }
    }

    if (descriptor.onError) {
        try {
            descriptor.onError(actionError);
        } catch (callbackError) {
            console.error('[ActionExecutor] onError callback failed:', callbackError);
        }
    } else if (!globalErrorHandler) {
        console.error('[ActionExecutor] Action failed:', rawError);
    }
}

/**
 * Handle a failed action by attempting CSRF recovery, applying validation
 * errors, emitting the failure hook, and invoking error handlers.
 *
 * @param descriptor - The action descriptor containing error callbacks.
 * @param error - The caught error value.
 * @param element - The element that triggered the action.
 * @param event - The original event, or undefined.
 * @param form - The enclosing form element, or null if none.
 * @param actionStartTime - The timestamp when the action started.
 * @returns True if CSRF recovery was initiated and the caller should return early.
 */
async function handleActionFailure(
    descriptor: ActionDescriptor,
    error: unknown,
    element: HTMLElement,
    event: Event | undefined,
    form: HTMLFormElement | null,
    actionStartTime: number
): Promise<boolean> {
    const context = debugContext();
    const actionError = error as ActionError;

    const errorCode = typeof actionError.data === 'string' ? actionError.data : undefined;
    if (isCSRFError(actionError.status, {error: errorCode})) {
        const recovered = attemptCSRFRecovery(
            {error: errorCode},
            element,
            () => { void executeAction(descriptor, element, event); }
        );
        if (recovered) { return true; }
    }

    if (actionError._helpers && actionError._helpers.length > 0) {
        await executeHelpers(actionError._helpers as HelperCall[], element, event);
    }

    if (actionError.status === HTTP_STATUS_UNPROCESSABLE && actionError.validationErrors && form) {
        applyServerErrors(form, actionError.validationErrors);
    }

    hookManager?.emit(HookEvent.ACTION_COMPLETE, {
        action: descriptor.action,
        method: descriptor.method ?? 'POST',
        elementTag: element.tagName.toLowerCase(),
        success: false,
        statusCode: actionError.status,
        duration: Date.now() - actionStartTime,
        timestamp: Date.now()
    });

    debugRun(context, () => invokeErrorHandlers(actionError, descriptor, error));

    return false;
}

/**
 * Core action execution logic (without debounce wrapper).
 *
 * @param descriptor - The action descriptor to execute.
 * @param element - The element triggering the action.
 * @param event - Optional event that triggered the action.
 */
async function executeAction(
    descriptor: ActionDescriptor,
    element: HTMLElement,
    event?: Event
): Promise<void> {
    const context = debugContext();
    const actionStartTime = Date.now();
    const form = element.closest('form') as HTMLFormElement | null;

    if (!validateAndEmitStart(descriptor, element, form, actionStartTime, event)) {
        return;
    }

    if (descriptor.optimistic) {
        try {
            descriptor.optimistic();
        } catch (error) {
            console.error('[ActionExecutor] Optimistic update failed:', error);
        }
    }

    if (descriptor.loading !== undefined) {
        showLoading(descriptor.loading, element);
    }

    try {
        const response = await executeServerRequest(descriptor, element);
        await debugRun(context, () => handleActionSuccess(descriptor, response, element, event, form, actionStartTime));
    } catch (error) {
        const recovered = await debugRun(context, () => handleActionFailure(descriptor, error, element, event, form, actionStartTime));
        if (recovered) { return; }
        throw error;
    } finally {
        const onComplete = descriptor.onComplete;
        if (onComplete) {
            try {
                debugRun(context, () => onComplete.call(descriptor));
            } catch (error) {
                console.error('[ActionExecutor] onComplete callback failed:', error);
            }
        }

        if (descriptor.loading !== undefined) {
            hideLoading(descriptor.loading, element);
        }
    }
}

/** Runs one send of an action, once any debounce has passed. */
type ActionRunner = (descriptor: ActionDescriptor, element: HTMLElement, event?: Event) => Promise<void>;

/**
 * Sends an action through the repeat guard.
 *
 * While the same action is in flight from the same element, or from the
 * same form for a submit, a second send is ignored. The element with the
 * pk-allow-repeat attribute opts out.
 *
 * @param descriptor - The action descriptor to execute.
 * @param element - The element the action is bound to.
 * @param event - Optional event that triggered the action.
 * @returns A promise that settles with the send, or at once when it is ignored.
 */
function executeGuardedAction(
    descriptor: ActionDescriptor,
    element: HTMLElement,
    event?: Event
): Promise<void> {
    return repeatGuard.run(
        {
            actionName: descriptor.action,
            element,
            event,
            holdMilliseconds: guardHoldMilliseconds(descriptor.timeout)
        },
        () => executeAction(descriptor, element, event)
    );
}

/**
 * Runs an action, after its debounce delay when it has one.
 *
 * @param descriptor - The action descriptor to execute.
 * @param element - The triggering element.
 * @param event - Optional event that triggered the action.
 * @param runner - Sends the action once any debounce has passed.
 * @returns A promise that settles with the send.
 */
function scheduleAction(
    descriptor: ActionDescriptor,
    element: HTMLElement,
    event: Event | undefined,
    runner: ActionRunner
): Promise<void> {
    if (!descriptor.debounce || descriptor.debounce <= 0) {
        return runner(descriptor, element, event);
    }

    const debounceKey = getDebounceKey(descriptor.action, element);
    clearDebounce(debounceKey);

    return new Promise<void>((resolve, reject) => {
        const timer = setTimeout(() => {
            debounceTimers.delete(debounceKey);
            runner(descriptor, element, event).then(resolve).catch((err: unknown) => {
                console.error('[ActionExecutor] Debounced action failed:', err);
                reject(err instanceof Error ? err : new Error(String(err)));
            });
        }, descriptor.debounce);

        debounceTimers.set(debounceKey, timer);
    });
}

/**
 * Handles an action descriptor through its full lifecycle.
 *
 * Applies debounce if configured, ignores a repeat of the same action from
 * the same element while it is in flight, runs optimistic updates, shows
 * loading state, calls the server action (with retry if configured),
 * processes helpers, invokes success/error callbacks, and always calls
 * onComplete.
 *
 * @param descriptor - The action descriptor to execute.
 * @param element - The triggering element (for loading state).
 * @param event - The original event (optional).
 */
export async function handleAction(
    descriptor: ActionDescriptor,
    element: HTMLElement,
    event?: Event
): Promise<void> {
    return scheduleAction(descriptor, element, event, executeGuardedAction);
}

/**
 * Holds options for direct action calls.
 */
export interface DirectCallOptions {
    /** Request timeout in milliseconds. */
    timeout?: number;
    /** AbortSignal for external cancellation. */
    signal?: AbortSignal;
    /** When true, server-response helpers are not auto-executed. */
    suppressHelpers?: boolean;
    /** Progress callback - when set, uses SSE transport instead of standard HTTP. */
    onProgress?: (data: unknown, eventType: string) => void;
    /** Retry configuration for SSE streams - enables auto-reconnection on connection drop. */
    retryStream?: RetryStreamConfig;
}

/**
 * Holds the response from a direct action call.
 */
export interface DirectCallResponse<T = unknown> {
    /** The typed response data from the action. */
    data: T;
    /** HTTP status code from the server. */
    status: number;
    /** Optional message from the server. */
    message?: string;
    /** Helper calls from the server response (available when suppressHelpers is used). */
    helpers?: HelperCall[];
}

/** Content type for SSE responses. */
const SSE_CONTENT_TYPE = 'text/event-stream';

/** Accept header value to request SSE transport. */
const SSE_ACCEPT_HEADER = 'text/event-stream';

/**
 * Calculates the delay for an SSE reconnection attempt.
 *
 * @param attempt - Current attempt number (0-based).
 * @param config - Retry stream configuration.
 * @returns Delay in milliseconds.
 */
function calculateSSEReconnectDelay(attempt: number, config: RetryStreamConfig): number {
    const baseDelay = config.baseDelay ?? DEFAULT_SSE_RECONNECT_DELAY;
    const maxDelay = config.maxDelay ?? MAX_SSE_RECONNECT_DELAY;
    const backoff = config.backoff ?? 'linear';

    if (backoff === 'linear') {
        return Math.min(baseDelay * (attempt + 1), maxDelay);
    }

    return Math.min(baseDelay * Math.pow(2, attempt), maxDelay);
}

/**
 * Parameters for the internal SSE transport implementation.
 */
interface SSEInternalParams {
    /** The action name to execute. */
    actionName: string;
    /** Arguments to pass to the action. */
    args: unknown[];
    /** HTTP method to use. */
    method: string;
    /** CSRF action token for the request. */
    actionToken: string | null;
    /** CSRF ephemeral token for the request. */
    ephemeralToken: string | null;
    /** Callback invoked for each SSE event. */
    onProgress: (data: unknown, eventType: string) => void;
    /** Optional timeout and abort signal. */
    options?: ExecuteOptions;
    /** Last received event ID for resumption. */
    lastEventId?: string;
    /** Callback invoked when an event with an id field is received. */
    onEventId?: (id: string) => void;
    /**
     * onArgumentsPrepared receives the arguments used for the request after captcha
     * refresh.
     */
    onArgumentsPrepared?: (args: unknown[]) => void;
}

/**
 * Builds the HTTP headers for an SSE request.
 *
 * @param actionToken - CSRF action token.
 * @param ephemeralToken - CSRF ephemeral token.
 * @param lastEventId - Optional last event ID for resumption.
 * @returns The headers object.
 */
function buildSSEHeaders(
    actionToken: string | null,
    ephemeralToken: string | null,
    lastEventId?: string
): HeadersInit {
    const headers: HeadersInit = {
        'Content-Type': 'application/json',
        'Accept': SSE_ACCEPT_HEADER
    };

    if (actionToken && ephemeralToken) {
        headers['X-CSRF-Action-Token'] = actionToken;
    }

    if (lastEventId) {
        headers['Last-Event-ID'] = lastEventId;
    }

    return headers;
}

/**
 * Builds the URL for an SSE request, appending the ephemeral token as a query parameter.
 *
 * @param actionName - The action name.
 * @param actionToken - CSRF action token.
 * @param ephemeralToken - CSRF ephemeral token.
 * @returns The fully constructed URL.
 */
function buildSSEUrl(actionName: string, actionToken: string | null, ephemeralToken: string | null): string {
    let url = `/_piko/actions/${actionName}`;
    if (actionToken && ephemeralToken) {
        url += `?_csrf_ephemeral_token=${encodeURIComponent(ephemeralToken)}`;
    }
    return url;
}

/**
 * readErrorBody reads the body of a failed response for its error details.
 *
 * @param response - The fetch Response whose status is not OK.
 * @param method - The HTTP method of the request.
 * @returns The parsed body, or an empty object when there is no body or it is not JSON.
 */
async function readErrorBody(response: Response, method: string): Promise<ActionResponseData> {
    if (responseHasNoBody(response, method)) {
        return {};
    }
    try {
        return (await response.json()) as ActionResponseData;
    } catch {
        return {};
    }
}

/**
 * buildSSERequest builds the URL and body for an SSE request. GET and HEAD requests carry
 * their arguments in the query string and every other method carries them in a JSON body.
 *
 * @param actionName - The action name.
 * @param args - The action arguments.
 * @param method - The HTTP method.
 * @param actionToken - CSRF action token.
 * @param ephemeralToken - CSRF ephemeral token.
 * @returns The request URL and body.
 * @throws ActionQueryEncodingError when GET or HEAD arguments cannot go in a query
 * string.
 */
function buildSSERequest(
    actionName: string,
    args: unknown[],
    method: string,
    actionToken: string | null,
    ephemeralToken: string | null
): {url: string; body: string | undefined} {
    if (methodCarriesBody(method)) {
        return {url: buildSSEUrl(actionName, actionToken, ephemeralToken), body: JSON.stringify(marshalActionArgs(args))};
    }
    const queryToken = actionToken ? ephemeralToken : null;
    return {url: buildQueryURL(actionName, `/_piko/actions/${actionName}`, args, queryToken), body: undefined};
}

/**
 * readSSEResponse reads a successful response as an event stream or JSON. Successful HEAD
 * and 204 responses resolve to undefined.
 *
 * @param response - The fetch Response.
 * @param method - The HTTP method of the request.
 * @param handlers - Receive each stream event and event id.
 * @param signal - Stops reading the stream when the request is aborted.
 * @returns The completion data from the stream, the parsed JSON body, or undefined.
 * @throws ActionError when the status is not OK or the body is not valid JSON.
 */
async function readSSEResponse(
    response: Response,
    method: string,
    handlers: Parameters<typeof readSSEStream>[1],
    signal: AbortSignal
): Promise<unknown> {
    if (!response.ok) {
        throw failedResponseError(response.status, await readErrorBody(response, method));
    }
    if (responseHasNoBody(response, method)) {
        return undefined;
    }

    const contentType = response.headers.get('Content-Type') ?? '';
    if (contentType.startsWith(SSE_CONTENT_TYPE) && response.body) {
        return readSSEStream(response.body, handlers, signal);
    }

    try {
        return (await response.json()) as ActionResponseData;
    } catch {
        throw createActionError(response.status, 'Failed to parse server response');
    }
}

/**
 * executeServerActionSSEInternal sends an action request and forwards streamed events to
 * the progress callback. Each attempt refreshes its single-use captcha token within the
 * request timeout. A JSON response supplies the result when the server does not stream.
 *
 * @param params - The SSE request parameters.
 * @returns The stream result, the JSON response or undefined for HEAD and 204 responses.
 */
async function executeServerActionSSEInternal(params: SSEInternalParams): Promise<unknown> {
    const {actionName, args, method, actionToken, ephemeralToken, onProgress, options, lastEventId, onEventId} = params;

    const progress = debugBind(onProgress);
    const eventID = onEventId ? debugBind(onEventId) : undefined;
    const headers = buildSSEHeaders(actionToken, ephemeralToken, lastEventId);
    const {controller, timeoutId} = createRequestAbortController(options);

    try {
        return await sendWithCaptchaToken(actionName, args, controller.signal, async (preparedArgs) => {
            params.onArgumentsPrepared?.(preparedArgs);
            const {url, body} = buildSSERequest(actionName, preparedArgs, method, actionToken, ephemeralToken);
            const response = await fetch(url, {
                method,
                headers: debugRequest(url, headers),
                credentials: 'same-origin',
                body,
                signal: controller.signal
            });
            runtimeVersionGate.observe(response.headers);
            return readSSEResponse(response, method, {onEvent: onProgress, onEventId}, controller.signal);
        });
    } catch (error) {
        return rethrowAsActionError(error, options);
    } finally {
        if (timeoutId) {
            clearTimeout(timeoutId);
        }
    }
}

/**
 * Executes a server action via SSE transport without retry.
 *
 * @param params - The SSE request parameters.
 * @returns The completion data from the SSE stream.
 */
async function executeServerActionSSE(params: SSEInternalParams): Promise<unknown> {
    return executeServerActionSSEInternal(params);
}

/**
 * Parameters for SSE transport with auto-reconnection.
 */
interface SSERetryParams {
    /** The action name to execute. */
    actionName: string;
    /** Arguments to pass to the action. */
    args: unknown[];
    /** HTTP method to use. */
    method: string;
    /** CSRF action token for the request. */
    actionToken: string | null;
    /** CSRF ephemeral token for the request. */
    ephemeralToken: string | null;
    /** Callback invoked for each SSE event. */
    onProgress: (data: unknown, eventType: string) => void;
    /** Retry stream configuration. */
    retryConfig: RetryStreamConfig;
    /** Optional timeout and abort signal. */
    options?: ExecuteOptions;
    /**
     * Re-reads fresh CSRF tokens before each reconnect. When omitted, the tokens
     * captured at first connect are reused for every reconnect.
     */
    refreshTokens?: () => CSRFTokens;
}

/**
 * isSSECSRFError recognises a forbidden SSE request with an expired or invalid CSRF
 * token.
 *
 * @param error - The action error to inspect.
 * @returns True when the error is a recoverable CSRF failure.
 */
function isSSECSRFError(error: ActionError): boolean {
    return error.status === HTTP_STATUS_FORBIDDEN &&
        (error.data === CSRF_ERROR_EXPIRED || error.data === CSRF_ERROR_INVALID);
}

/**
 * Decides whether an SSE stream error should trigger a reconnect.
 *
 * @param error - The action error to classify.
 * @param retryableStatuses - HTTP statuses treated as transient.
 * @returns True when a reconnect should be attempted.
 */
function isReconnectableSSEError(error: ActionError, retryableStatuses: readonly number[]): boolean {
    if (error.message === 'Request cancelled') {
        return false;
    }
    if (isSSECSRFError(error)) {
        return true;
    }
    if (retryableStatuses.includes(error.status)) {
        return true;
    }
    if (error.data !== undefined) {
        return false;
    }
    return error.status === 0;
}

/**
 * Resolves the CSRF tokens for the next reconnect attempt. Re-reads the DOM when
 * refresh is enabled, keeping the previous token for any field that comes back
 * null so a transient empty read can't drop a working token.
 *
 * @param tokens - The tokens used for the failed attempt.
 * @param params - The SSE retry parameters.
 * @returns The tokens to use for the next attempt.
 */
function nextReconnectTokens(tokens: CSRFTokens, params: SSERetryParams): CSRFTokens {
    const {retryConfig, refreshTokens} = params;
    if (retryConfig.refreshTokensOnReconnect === false || !refreshTokens) {
        return tokens;
    }
    const refreshed = refreshTokens();
    return {
        actionToken: refreshed.actionToken ?? tokens.actionToken,
        ephemeralToken: refreshed.ephemeralToken ?? tokens.ephemeralToken
    };
}

/**
 * Handles a failed SSE attempt for {@link executeServerActionSSEWithRetry}:
 * either throws to terminate the stream, or fires the retry callbacks, waits the
 * backoff and returns the tokens for the next attempt. Budget exhaustion throws
 * a summary error that keeps the last failure's status. When token refresh is
 * enabled the CSRF pair is re-read from the DOM, but a null read never overwrites
 * a working token.
 *
 * @param error - The error thrown by the failed attempt.
 * @param reconnectCount - Reconnect attempts already made.
 * @param tokens - The CSRF tokens used for the failed attempt.
 * @param params - The SSE retry parameters.
 * @returns The CSRF tokens to use for the next attempt.
 */
async function handleSSEStreamError(
    error: unknown,
    reconnectCount: number,
    tokens: CSRFTokens,
    params: SSERetryParams
): Promise<CSRFTokens> {
    const {retryConfig, options} = params;
    const retryableStatuses = retryConfig.retryableStatuses ?? DEFAULT_SSE_RETRYABLE_STATUSES;

    if (!isReconnectableSSEError(error as ActionError, retryableStatuses)) {
        retryConfig.onError?.(error, false);
        throw error;
    }

    if (reconnectCount >= retryConfig.maxReconnects) {
        retryConfig.onError?.(error, false);
        throw createActionError((error as ActionError).status,
            `SSE stream failed after ${reconnectCount} reconnection attempts`);
    }

    retryConfig.onError?.(error, true);
    retryConfig.onDisconnect?.();

    await delay(calculateSSEReconnectDelay(reconnectCount, retryConfig));

    if (options?.signal?.aborted) {
        throw createActionError(0, 'Request cancelled');
    }

    return nextReconnectTokens(tokens, params);
}

/**
 * executeServerActionSSEWithRetry reconnects after transport failures, retryable HTTP
 * statuses and recoverable CSRF errors. Cancellation and application errors end the
 * stream.
 *
 * On reconnect, the client sends the last event ID so the server can resume. It refreshes
 * tokens using the arguments sent on the previous attempt.
 *
 * @param params - The SSE retry parameters.
 * @returns The completion data from the SSE stream.
 */
async function executeServerActionSSEWithRetry(params: SSERetryParams): Promise<unknown> {
    const {actionName, method, onProgress, retryConfig, options} = params;
    let tokens = {actionToken: params.actionToken, ephemeralToken: params.ephemeralToken};
    let args = params.args;
    let reconnectCount = 0;
    let lastEventId: string | undefined;

    for (;;) {
        try {
            let isReconnection = reconnectCount > 0;
            const wrappedOnProgress = (data: unknown, eventType: string): void => {
                if (isReconnection) {
                    reconnectCount = 0;
                    isReconnection = false;
                }
                onProgress(data, eventType);
            };

            return await executeServerActionSSEInternal({
                actionName, args, method,
                actionToken: tokens.actionToken,
                ephemeralToken: tokens.ephemeralToken,
                onProgress: wrappedOnProgress,
                options,
                lastEventId,
                onEventId: (id: string) => { lastEventId = id; },
                onArgumentsPrepared: (prepared: unknown[]) => { args = prepared; }
            });
        } catch (error) {
            tokens = await handleSSEStreamError(error, reconnectCount, tokens, params);
            reconnectCount++;
            retryConfig.onReconnect?.(reconnectCount);
        }
    }
}

/**
 * Executes an action directly and returns the typed response.
 *
 * Used by ActionBuilder.call() for imperative action execution.
 * Helpers are processed automatically before returning.
 *
 * @param actionName - The action name (e.g., 'media.Search').
 * @param args - Arguments to pass to the action.
 * @param method - HTTP method (default: POST).
 * @param options - Optional timeout, abort signal, and progress callback.
 * @returns The action response with typed data.
 */
export async function callServerActionDirect<T = unknown>(
    actionName: string,
    args: unknown[],
    method: string = 'POST',
    options?: DirectCallOptions
): Promise<DirectCallResponse<T>> {
    const {actionToken, ephemeralToken} = getCSRFTokens();

    if (options?.onProgress) {
        let data: unknown;
        const sseOptions: ExecuteOptions = {timeout: options.timeout, signal: options.signal};

        if (options.retryStream) {
            data = await executeServerActionSSEWithRetry({
                actionName, args, method,
                actionToken, ephemeralToken,
                onProgress: options.onProgress,
                retryConfig: options.retryStream,
                options: sseOptions,
                refreshTokens: () => getCSRFTokens()
            });
        } else {
            data = await executeServerActionSSE({
                actionName, args, method,
                actionToken, ephemeralToken,
                onProgress: options.onProgress,
                options: sseOptions
            });
        }

        return {
            data: data as T,
            status: HTTP_STATUS_OK,
            message: undefined,
            helpers: undefined
        };
    }

    const response = await executeServerAction(
        actionName,
        args,
        method,
        actionToken,
        ephemeralToken,
        options
    ) as ActionResponseData;

    const helpers = response._helpers;

    if (!options?.suppressHelpers && helpers && helpers.length > 0) {
        await executeHelpers(helpers, document.body);
    }

    return {
        data: (response.data ?? response) as T,
        status: response.status ?? HTTP_STATUS_OK,
        message: response.message,
        helpers
    };
}

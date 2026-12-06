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

/// <reference path="../../../shared/types/index.d.ts" />

/** ToastsModuleConfig holds the toast settings supplied by the server. */
type ToastsModuleConfig = import('@piko/shared-types').ToastsModuleConfig;

/** SHOW_TOAST_EVENT names the document event that requests a toast. */
export const SHOW_TOAST_EVENT = 'pk-show-toast';

/** DEFAULT_DURATION_MS sets the display time when the toast and configuration omit it. */
export const DEFAULT_DURATION_MS = 5000;

/** DEFAULT_MAX_VISIBLE limits visible toasts when the configuration omits a limit. */
export const DEFAULT_MAX_VISIBLE = 5;

/** DEFAULT_POSITION selects the default screen corner. */
export const DEFAULT_POSITION = 'bottom-right';

/** MAX_DURATION_MS is the longest display time supported by a JavaScript timer. */
export const MAX_DURATION_MS = 2_147_483_647;

/** LEAVE_TRANSITION_MS sets the delay before a dismissed toast leaves the document. */
export const LEAVE_TRANSITION_MS = 200;

/** STYLE_ELEMENT_ID identifies the fallback style element for toast styles. */
const STYLE_ELEMENT_ID = 'piko-toast-styles';

/** KNOWN_VARIANTS lists the severity names supported by the default toast styles. */
const KNOWN_VARIANTS = new Set(['success', 'error', 'warning', 'info']);

/** POSITION_ALIASES maps accepted position spellings to their canonical names. */
const POSITION_ALIASES: Record<string, string> = {
    'top-right': 'top-right',
    'top-left': 'top-left',
    'bottom-right': 'bottom-right',
    'bottom-left': 'bottom-left',
    'top-centre': 'top-centre',
    'top-center': 'top-centre',
    'bottom-centre': 'bottom-centre',
    'bottom-center': 'bottom-centre',
};

/**
 * TOAST_STYLES defines default styles with zero selector specificity. Projects can
 * override them in CSS or customise the --piko-toast-* properties.
 */
export const TOAST_STYLES = `
:where(.piko-toast-container) {
    position: fixed;
    z-index: var(--piko-toast-z-index, 10000);
    display: flex;
    flex-direction: column;
    gap: var(--piko-toast-gap, 8px);
    width: var(--piko-toast-width, 360px);
    max-width: calc(100vw - 2 * var(--piko-toast-offset, 16px));
    pointer-events: none;
}
:where(.piko-toast-container[data-position^="top"]) { top: var(--piko-toast-offset, 16px); }
:where(.piko-toast-container[data-position^="bottom"]) { bottom: var(--piko-toast-offset, 16px); flex-direction: column-reverse; }
:where(.piko-toast-container[data-position$="right"]) { right: var(--piko-toast-offset, 16px); }
:where(.piko-toast-container[data-position$="left"]) { left: var(--piko-toast-offset, 16px); }
:where(.piko-toast-container[data-position$="centre"]) { left: 50%; transform: translateX(-50%); }
:where(.piko-toast) {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    box-sizing: border-box;
    padding: var(--piko-toast-padding, 12px 16px);
    border-left: 4px solid var(--piko-toast-accent, var(--piko-toast-info, #2563eb));
    border-radius: var(--piko-toast-border-radius, 8px);
    background: var(--piko-toast-background, #1f2937);
    color: var(--piko-toast-color, #f9fafb);
    box-shadow: var(--piko-toast-shadow, 0 10px 25px rgba(0, 0, 0, 0.2));
    font: var(--piko-toast-font, inherit);
    pointer-events: auto;
    opacity: 1;
    transform: none;
    transition: opacity ${LEAVE_TRANSITION_MS}ms ease, transform ${LEAVE_TRANSITION_MS}ms ease;
}
@starting-style { :where(.piko-toast) { opacity: 0; transform: translateY(8px); } }
:where(.piko-toast[data-variant="success"]) { --piko-toast-accent: var(--piko-toast-success, #16a34a); }
:where(.piko-toast[data-variant="error"]) { --piko-toast-accent: var(--piko-toast-error, #dc2626); }
:where(.piko-toast[data-variant="warning"]) { --piko-toast-accent: var(--piko-toast-warning, #d97706); }
:where(.piko-toast[data-variant="info"]) { --piko-toast-accent: var(--piko-toast-info, #2563eb); }
:where(.piko-toast.piko-toast--leaving) { opacity: 0; transform: translateY(8px); }
:where(.piko-toast__message) { flex: 1; margin: 0; overflow-wrap: anywhere; }
:where(.piko-toast__close) {
    flex: none;
    margin: 0;
    padding: 0 4px;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    font-size: 1.25em;
    line-height: 1;
    cursor: pointer;
    opacity: 0.7;
}
:where(.piko-toast__close:hover, .piko-toast__close:focus-visible) { opacity: 1; }
@media (prefers-reduced-motion: reduce) { :where(.piko-toast) { transition: none; } }
`;

/** ResolvedToastsConfig holds the settings used to display toasts. */
export interface ResolvedToastsConfig {
    /** position sets the position of the toast container. */
    position: string;
    /** defaultDuration sets the default display time in milliseconds. */
    defaultDuration: number;
    /** maxVisible limits how many toasts can appear at once. */
    maxVisible: number;
}

/** ShowToastDetail supplies the contents of a pk-show-toast event. */
export interface ShowToastDetail {
    /** message supplies the text to display. */
    message?: unknown;
    /** variant selects the severity, such as "success" or "error". */
    variant?: unknown;
    /**
     * duration sets the display time in milliseconds. Zero keeps the toast until
     * dismissal.
     */
    duration?: unknown;
}

/** ToastController displays toasts and removes the renderer on teardown. */
export interface ToastController {
    /**
     * show shows a toast directly, without going through the document event.
     *
     * @param detail - The message, variant and duration of the toast.
     * @returns The toast element, or null when the detail has no message.
     */
    show(detail: ShowToastDetail): HTMLElement | null;
    /** destroy removes the event listener and every toast currently shown. */
    destroy(): void;
}

/**
 * resolveToastsConfig normalises the position and applies defaults to unsupported
 * settings.
 *
 * @param config - The raw config from `pk.getModuleConfig('toasts')`, or null.
 * @returns The config with every field set to a valid value.
 */
export function resolveToastsConfig(config: ToastsModuleConfig | null | undefined): ResolvedToastsConfig {
    const rawPosition = typeof config?.position === 'string' ? config.position.trim().toLowerCase() : '';
    const position = POSITION_ALIASES[rawPosition] ?? DEFAULT_POSITION;
    if (rawPosition !== '' && !(rawPosition in POSITION_ALIASES)) {
        console.warn(`[piko/toasts] Unknown position "${config?.position}", using "${DEFAULT_POSITION}".`);
    }

    return {
        position,
        defaultDuration: positiveIntegerOr(config?.defaultDuration, DEFAULT_DURATION_MS, MAX_DURATION_MS),
        maxVisible: positiveIntegerOr(config?.maxVisible, DEFAULT_MAX_VISIBLE),
    };
}

/**
 * positiveIntegerOr floors a positive finite value and caps it at the maximum. Other
 * inputs use the fallback.
 *
 * @param value - The value to check.
 * @param fallback - The value to use when the input is not positive.
 * @param maximum - The largest value returned.
 * @returns The capped integer, which is zero for a positive fraction below one, or the
 * fallback.
 */
function positiveIntegerOr(value: unknown, fallback: number, maximum: number = Number.MAX_SAFE_INTEGER): number {
    if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
        return Math.min(Math.floor(value), maximum);
    }
    return fallback;
}

/**
 * resolveDuration calculates the display time for a toast.
 *
 * @param duration - The duration from the event detail, as a number or numeric string.
 * @param defaultDuration - The module's default display time.
 * @returns The display time in milliseconds, at most MAX_DURATION_MS. Zero means the
 * toast stays until dismissed.
 */
export function resolveDuration(duration: unknown, defaultDuration: number): number {
    let parsed: number = Number.NaN;
    if (typeof duration === 'number') {
        parsed = duration;
    } else if (typeof duration === 'string' && duration.trim() !== '') {
        parsed = Number(duration);
    }
    if (!Number.isFinite(parsed) || parsed < 0) {
        return defaultDuration;
    }
    return Math.min(Math.floor(parsed), MAX_DURATION_MS);
}

/**
 * ensureToastStyles installs the default styles once per document. It uses a
 * constructable stylesheet when available and otherwise applies the page's CSP nonce to a
 * style element.
 *
 * @param doc - The document to style.
 */
export function ensureToastStyles(doc: Document): void {
    const marked = doc as Document & { __pikoToastStyles?: boolean };
    if (marked.__pikoToastStyles || doc.getElementById(STYLE_ELEMENT_ID)) {
        return;
    }

    const view = doc.defaultView as (Window & typeof globalThis) | null;
    const SheetConstructor = view?.CSSStyleSheet;
    if (SheetConstructor && 'adoptedStyleSheets' in doc && typeof SheetConstructor.prototype.replaceSync === 'function') {
        try {
            const sheet = new SheetConstructor();
            sheet.replaceSync(TOAST_STYLES);
            doc.adoptedStyleSheets = [...doc.adoptedStyleSheets, sheet];
            marked.__pikoToastStyles = true;
            return;
        } catch (error) {
            console.warn('[piko/toasts] Constructable stylesheet failed, using a style element.', error);
        }
    }

    const style = doc.createElement('style');
    style.id = STYLE_ELEMENT_ID;
    const token = readPageToken(doc);
    if (token !== '') {
        style.nonce = token;
    }
    style.textContent = TOAST_STYLES;
    doc.head.appendChild(style);
    marked.__pikoToastStyles = true;
}

/**
 * readPageToken reads the page's Content Security Policy token from its first script that
 * has one.
 *
 * @param doc - The document to read from.
 * @returns The token, or an empty string when the page has none.
 */
function readPageToken(doc: Document): string {
    const script = doc.querySelector<HTMLScriptElement>('script[nonce]');
    if (!script) {
        return '';
    }
    if (script.nonce) {
        return script.nonce;
    }
    return script.getAttribute('nonce') ?? '';
}

/**
 * createToastElement builds a toast with a message and dismiss button.
 *
 * @param doc - The document that owns the element.
 * @param message - The text to show. It is set as text, never parsed as HTML.
 * @param variant - The severity variant.
 * @param onDismiss - Called when the dismiss button is clicked.
 * @returns The toast element.
 */
function createToastElement(doc: Document, message: string, variant: string, onDismiss: () => void): HTMLElement {
    const toast = doc.createElement('div');
    toast.className = 'piko-toast';
    toast.dataset.variant = KNOWN_VARIANTS.has(variant) ? variant : 'info';
    const urgent = variant === 'error' || variant === 'warning';
    toast.setAttribute('role', urgent ? 'alert' : 'status');
    toast.setAttribute('aria-live', urgent ? 'assertive' : 'polite');

    const text = doc.createElement('p');
    text.className = 'piko-toast__message';
    text.textContent = message;
    toast.appendChild(text);

    const close = doc.createElement('button');
    close.type = 'button';
    close.className = 'piko-toast__close';
    close.setAttribute('aria-label', 'Dismiss notification');
    close.textContent = '×';
    close.addEventListener('click', onDismiss);
    toast.appendChild(close);
    return toast;
}

/**
 * installToasts installs the toast renderer. It listens for `pk-show-toast` events on the
 * document and renders each one as a toast in a fixed container, honouring the module's
 * position, default duration and maximum visible count.
 *
 * A listener that calls `preventDefault()` on the event stops the default rendering, so a
 * project can draw its own toasts.
 *
 * @param config - The raw config from `pk.getModuleConfig('toasts')`, or null.
 * @param doc - The document to render into.
 * @returns A controller that can show toasts directly and remove the renderer.
 */
export function installToasts(config: ToastsModuleConfig | null | undefined, doc: Document = document): ToastController {
    const resolved = resolveToastsConfig(config);
    const timers = new Map<HTMLElement, ReturnType<typeof setTimeout>>();
    let container: HTMLElement | null = null;

    const getContainer = (): HTMLElement => {
        if (container?.isConnected) {
            return container;
        }
        container = doc.createElement('div');
        container.className = 'piko-toast-container';
        container.dataset.position = resolved.position;
        container.setAttribute('role', 'region');
        container.setAttribute('aria-label', 'Notifications');
        doc.body.appendChild(container);
        return container;
    };

    const remove = (toast: HTMLElement): void => {
        const timer = timers.get(toast);
        if (timer !== undefined) {
            clearTimeout(timer);
        }
        timers.delete(toast);
        toast.remove();
    };

    const dismiss = (toast: HTMLElement): void => {
        if (toast.classList.contains('piko-toast--leaving')) {
            return;
        }
        const timer = timers.get(toast);
        if (timer !== undefined) {
            clearTimeout(timer);
        }
        toast.classList.add('piko-toast--leaving');
        timers.set(toast, setTimeout(() => remove(toast), LEAVE_TRANSITION_MS));
    };

    const show = (detail: ShowToastDetail): HTMLElement | null => {
        const message = detail.message === undefined || detail.message === null ? '' : String(detail.message);
        if (message === '') {
            console.warn('[piko/toasts] Toast requested without a message.');
            return null;
        }
        const variant = typeof detail.variant === 'string' && detail.variant !== '' ? detail.variant : 'info';
        const duration = resolveDuration(detail.duration, resolved.defaultDuration);

        ensureToastStyles(doc);
        const host = getContainer();

        const toast = createToastElement(doc, message, variant, () => dismiss(toast));
        host.appendChild(toast);

        const active = Array.from(host.querySelectorAll<HTMLElement>('.piko-toast:not(.piko-toast--leaving)'));
        for (const oldest of active.slice(0, Math.max(0, active.length - resolved.maxVisible))) {
            dismiss(oldest);
        }

        if (duration > 0) {
            timers.set(toast, setTimeout(() => dismiss(toast), duration));
        }
        return toast;
    };

    const onShowToast = (event: Event): void => {
        const detail = ((event as CustomEvent<ShowToastDetail | undefined>).detail ?? {});
        queueMicrotask(() => {
            if (event.defaultPrevented) {
                return;
            }
            show(detail);
        });
    };

    doc.addEventListener(SHOW_TOAST_EVENT, onShowToast);

    return {
        show,
        destroy(): void {
            doc.removeEventListener(SHOW_TOAST_EVENT, onShowToast);
            for (const toast of Array.from(timers.keys())) {
                remove(toast);
            }
            container?.remove();
            container = null;
        },
    };
}

/**
 * buildToastDetail builds the detail for a `pk-show-toast` event from `showToast` helper
 * arguments.
 *
 * @param args - The message, variant and optional duration in milliseconds.
 * @returns The event detail, or null when no message was given.
 */
export function buildToastDetail(args: unknown[]): ShowToastDetail | null {
    const message = args[0];
    if (message === undefined || message === null || message === '') {
        return null;
    }
    const detail: ShowToastDetail = {
        message: String(message),
        variant: args[1] === undefined || args[1] === null || args[1] === '' ? 'info' : String(args[1]),
    };
    if (args[2] !== undefined && args[2] !== null && args[2] !== '') {
        const duration = Number(args[2]);
        if (Number.isFinite(duration)) {
            detail.duration = duration;
        }
    }
    return detail;
}

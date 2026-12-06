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

/** ModalsModuleConfig holds the modal settings supplied by the server. */
type ModalsModuleConfig = import('@piko/shared-types').ModalsModuleConfig;

/** BACKDROP_ATTRIBUTE marks a descendant as part of a modal's backdrop. */
export const BACKDROP_ATTRIBUTE = 'modal-backdrop';

/** ModalElement exposes a modal's optional close method and open flag. */
export interface ModalElement extends HTMLElement {
    /** close closes the modal. */
    close?: () => void;
    /** open reports whether the component considers the modal open. */
    open?: boolean;
}

/** ModalHookPayload identifies the modal that opened or closed. */
interface ModalHookPayload {
    /** modalId holds the modal's ID or selector. */
    modalId?: string;
}

/** ModalHooks registers listeners for modal events. */
export interface ModalHooks {
    /**
     * on registers a callback for a hook event.
     *
     * @param event - The hook event to listen for.
     * @param callback - Receives the payload of each event.
     * @returns A function that removes the callback.
     */
    on<T = unknown>(event: 'modal:open' | 'modal:close', callback: (payload: T) => void): () => void;
}

/** ModalBehaviour provides a way to remove the installed modal listeners. */
export interface ModalBehaviour {
    /** destroy removes every listener the behaviour added. */
    destroy(): void;
}

/**
 * resolveModal finds the modal element a hook payload refers to.
 *
 * @param doc - The document to search.
 * @param modalId - The element id or selector from the hook payload.
 * @returns The modal element, or null when it cannot be found.
 */
function resolveModal(doc: Document, modalId: string | undefined): ModalElement | null {
    if (!modalId) {
        return null;
    }
    const byId = doc.getElementById(modalId);
    if (byId) {
        return byId as ModalElement;
    }
    try {
        return doc.querySelector<ModalElement>(modalId);
    } catch {
        return null;
    }
}

/**
 * isOpen reports whether a modal element is currently open.
 *
 * @param modal - The modal element.
 * @returns True when the modal is connected and has an `open` attribute or an `open`
 * property set to true.
 */
function isOpen(modal: ModalElement): boolean {
    return modal.isConnected && (modal.hasAttribute('open') || modal.open === true);
}

/**
 * pruneDisconnected removes detached modals from the tracking set.
 *
 * @param tracked - Modals the core reported as opened, in opening order.
 */
function pruneDisconnected(tracked: Set<ModalElement>): void {
    for (const modal of tracked) {
        if (!modal.isConnected) {
            tracked.delete(modal);
        }
    }
}

/**
 * topmostOpenModal finds the most recently opened modal tracked by the core. If none is
 * open, it selects the last open modal in document order.
 *
 * @param doc - The document to search.
 * @param tracked - Modals the core reported as opened, in opening order.
 * @returns The topmost open modal, or null when none is open.
 */
function topmostOpenModal(doc: Document, tracked: Set<ModalElement>): ModalElement | null {
    pruneDisconnected(tracked);
    const trackedOpen = Array.from(tracked).filter(isOpen);
    if (trackedOpen.length > 0) {
        return trackedOpen[trackedOpen.length - 1];
    }
    const marked = Array.from(doc.querySelectorAll<ModalElement>('[modal]')).filter(isOpen);
    return marked.length > 0 ? marked[marked.length - 1] : null;
}

/**
 * closeModal closes a modal with its `close()` method, or removes its `open` attribute
 * when it has no such method.
 *
 * @param modal - The modal to close.
 */
function closeModal(modal: ModalElement): void {
    if (typeof modal.close === 'function') {
        modal.close();
    } else {
        modal.removeAttribute('open');
    }
}

/**
 * backdropModalFor finds the open modal whose backdrop received a click.
 *
 * A click counts as a backdrop click when its innermost target is the modal element
 * itself, or an element with the `modal-backdrop` attribute inside it.
 *
 * @param event - The click event.
 * @param doc - The document to search.
 * @returns The modal whose backdrop was clicked, or null.
 */
function backdropModalFor(event: Event, doc: Document): ModalElement | null {
    const path = event.composedPath();
    const target = path[0];
    if (!(target instanceof Element)) {
        return null;
    }
    const isBackdrop = target.hasAttribute('modal') || target.hasAttribute(BACKDROP_ATTRIBUTE);
    if (!isBackdrop) {
        return null;
    }
    const view = doc.defaultView;
    for (const node of path) {
        if (view && node instanceof view.HTMLElement && node.hasAttribute('modal')) {
            const modal = node as ModalElement;
            return isOpen(modal) ? modal : null;
        }
    }
    return null;
}

/**
 * installModalBehaviour applies the modals module config to modal elements on the page.
 *
 * With the defaults, pressing Escape closes the topmost open modal, and a click on a
 * modal's backdrop closes that modal. `disableCloseOnEscape` and `disableCloseOnBackdrop`
 * turn these off. When they are set, the behaviour also stops the key press or click
 * before it reaches the modal's own handlers, so a component that closes itself on Escape
 * or on a backdrop click stays open too.
 *
 * A modal is an element with a `modal` attribute. It counts as open while it has an
 * `open` attribute or an `open` property set to true. Modals the core opens through
 * `pk.modal.open` are tracked so the most recently opened one closes first. Its backdrop
 * is the modal element itself or a descendant with a `modal-backdrop` attribute.
 *
 * @param config - The raw config from `pk.getModuleConfig('modals')`, or null.
 * @param hooks - The `piko.hooks` API used to track modals opened by the core.
 * @param doc - The document to apply the behaviour to.
 * @returns A handle that removes the behaviour.
 */
export function installModalBehaviour(
    config: ModalsModuleConfig | null | undefined,
    hooks: ModalHooks | null,
    doc: Document = document,
): ModalBehaviour {
    const closeOnEscape = config?.disableCloseOnEscape !== true;
    const closeOnBackdrop = config?.disableCloseOnBackdrop !== true;
    const tracked = new Set<ModalElement>();
    const view = doc.defaultView;
    const cleanups: (() => void)[] = [];

    if (hooks) {
        cleanups.push(hooks.on<ModalHookPayload>('modal:open', (payload) => {
            pruneDisconnected(tracked);
            const modal = resolveModal(doc, payload.modalId);
            if (modal) {
                tracked.delete(modal);
                tracked.add(modal);
            }
        }));
        cleanups.push(hooks.on<ModalHookPayload>('modal:close', (payload) => {
            const modal = resolveModal(doc, payload.modalId);
            if (modal) {
                tracked.delete(modal);
            }
        }));
    }

    const listen = (target: EventTarget | null, type: string, handler: (event: Event) => void, capture: boolean): void => {
        if (!target) {
            return;
        }
        target.addEventListener(type, handler, capture);
        cleanups.push(() => target.removeEventListener(type, handler, capture));
    };

    if (closeOnEscape) {
        listen(view, 'keydown', (event) => {
            const keyEvent = event as KeyboardEvent;
            if (keyEvent.key !== 'Escape' || keyEvent.defaultPrevented) {
                return;
            }
            const modal = topmostOpenModal(doc, tracked);
            if (modal) {
                closeModal(modal);
            }
        }, false);
    } else {
        listen(view, 'keydown', (event) => {
            if ((event as KeyboardEvent).key === 'Escape' && topmostOpenModal(doc, tracked)) {
                event.stopPropagation();
            }
        }, true);
    }

    if (closeOnBackdrop) {
        listen(view, 'click', (event) => {
            if (event.defaultPrevented) {
                return;
            }
            const modal = backdropModalFor(event, doc);
            if (modal) {
                closeModal(modal);
            }
        }, false);
    } else {
        listen(view, 'click', (event) => {
            if (backdropModalFor(event, doc)) {
                event.stopPropagation();
            }
        }, true);
    }

    return {
        destroy(): void {
            for (const cleanup of cleanups.splice(0)) {
                cleanup();
            }
            tracked.clear();
        },
    };
}

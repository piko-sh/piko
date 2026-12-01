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

import { waitForPiko } from '../../../shared/utils';
import { installModalBehaviour } from './modalBehaviour';

/** ModalsConfig holds the modal settings supplied by the server. */
type ModalsConfig = import('@piko/shared-types').ModalsModuleConfig;

/** HTMLElement augmented with an optional `close` and `update` method for modal elements. */
interface ModalElement extends HTMLElement {
    /** Closes the modal. */
    close?: () => void;
    /** Updates the modal content. */
    update?: () => void;
}

/** HTMLElement augmented with an optional `reload` method for partial elements. */
interface ReloadableElement extends HTMLElement {
    /** Reloads the partial from the server. */
    reload?: () => void;
}

/**
 * findHelperModal finds the named modal, or the modal enclosing the trigger when no name
 * is supplied.
 *
 * @param helperName - The helper's name, used in warnings.
 * @param triggerElement - The element that ran the helper.
 * @param modalName - The value of the target modal's `modal` attribute, if given.
 * @returns The modal, or null after logging a warning when there is none.
 */
function findHelperModal(helperName: string, triggerElement: HTMLElement, modalName: string | undefined): ModalElement | null {
    if (typeof modalName === 'string' && modalName) {
        const selector = `[modal="${modalName}"]`;
        const named = document.querySelector<ModalElement>(selector);
        if (!named) {
            console.warn(`${helperName}: Could not find any modal with selector: ${selector}`);
        }
        return named;
    }

    const enclosing = triggerElement.closest<ModalElement>('[modal]');
    if (!enclosing) {
        console.warn(`${helperName}: The triggering element is not inside a [modal].`, {triggerElement});
    }
    return enclosing;
}

/**
 * registerShowModal registers the `showModal` helper, which opens a modal by selector
 * from the trigger's `data-modal-*` attributes.
 *
 * @param pk - The Piko namespace instance.
 */
function registerShowModal(pk: typeof window.piko): void {
    pk.registerHelper('showModal', (element: HTMLElement, _event: Event) => {
        const selector = element.dataset.modalSelector;
        if (!selector) {
            console.warn('helpers.showModal() requires a "data-modal-selector" attribute.', element);
            return;
        }

        void pk.modal.open({
            selector,
            params: new Map(),
            title: element.dataset.modalTitle ?? '',
            message: element.dataset.modalMessage ?? '',
            cancelLabel: element.dataset.modalCancelMessage ?? '',
            triggerElement: element
        });
    });
}

/**
 * registerModalMethodHelpers registers the `closeModal` and `updateModal` helpers, which
 * call `close()` or `update()` on the current or named modal.
 *
 * @param pk - The Piko namespace instance.
 */
function registerModalMethodHelpers(pk: typeof window.piko): void {
    pk.registerHelper('closeModal', (triggerElement: HTMLElement, _event: Event, ...args: string[]) => {
        const modal = findHelperModal('closeModal', triggerElement, args[0]);
        if (!modal) {
            return;
        }
        if (typeof modal.close === 'function') {
            modal.close();
        } else {
            console.error(`The found modal does not have a public 'close()' method.`, {modalToClose: modal});
        }
    });

    pk.registerHelper('updateModal', (triggerElement: HTMLElement, _event: Event, ...args: string[]) => {
        const modal = findHelperModal('updateModal', triggerElement, args[0]);
        if (!modal) {
            return;
        }
        if (typeof modal.update === 'function') {
            modal.update();
        } else {
            console.error(`The found modal does not have a public 'update()' method.`, {modalToUpdate: modal});
        }
    });
}

/**
 * registerReloadPartial registers the `reloadPartial` helper, which reloads a server-side
 * partial by CSS selector and falls back to a `pk-reload-partial` custom event.
 *
 * @param pk - The Piko namespace instance.
 */
function registerReloadPartial(pk: typeof window.piko): void {
    pk.registerHelper('reloadPartial', (_triggerElement: HTMLElement, _event: Event, ...args: string[]) => {
        const selector = args[0];
        if (!selector || typeof selector !== 'string') {
            console.error('reloadPartial helper requires a CSS selector string as its first argument.');
            return;
        }

        const partialToReload: ReloadableElement | null = document.querySelector(selector);

        if (!partialToReload) {
            console.warn(`reloadPartial: Could not find an element with the selector "${selector}".`);
            return;
        }

        if (typeof partialToReload.reload === 'function') {
            partialToReload.reload();
        } else if (partialToReload.hasAttribute('partial') && partialToReload.hasAttribute('src')) {
            partialToReload.dispatchEvent(new CustomEvent('pk-reload-partial', {bubbles: true}));
        } else {
            console.error(`The element matching "${selector}" does not have a public 'reload()' method.`);
        }
    });
}

/**
 * initModals starts the modals extension. It applies the close-on-Escape and
 * close-on-backdrop settings from `piko.WithFrontendModule(piko.ModuleModals,
 * piko.ModalsConfig{...})` and registers the modal helpers.
 *
 * @param pk - The Piko namespace instance.
 */
function initModals(pk: typeof window.piko): void {
    installModalBehaviour(pk.getModuleConfig<ModalsConfig>('modals'), pk.hooks);
    registerShowModal(pk);
    registerModalMethodHelpers(pk);
    registerReloadPartial(pk);
    console.debug('[piko/modals] Extension loaded - helpers: showModal, closeModal, updateModal, reloadPartial');
}

waitForPiko('modals')
    .then(initModals)
    .catch((error: unknown) => console.error(error instanceof Error ? error.message : error));

export {};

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
import { buildToastDetail, installToasts, SHOW_TOAST_EVENT } from './toasts';

/** ToastsConfig holds the toast settings supplied by the server. */
type ToastsConfig = import('@piko/shared-types').ToastsModuleConfig;

/**
 * registerHelpers registers the `showToast` helper with the Piko framework.
 *
 * The helper dispatches a cancelable `pk-show-toast` custom event with the message,
 * variant (defaults to `"info"`), and optional duration in milliseconds provided as
 * positional arguments. When no duration is given, the renderer uses the module's
 * `defaultDuration`.
 *
 * @param pk - The Piko namespace instance.
 */
function registerHelpers(pk: typeof window.piko): void {
    pk.registerHelper('showToast', (_triggerElement: HTMLElement, _event: Event, ...args: string[]) => {
        const detail = buildToastDetail(args);
        if (!detail) {
            console.warn('showToast helper called without a message.');
            return;
        }

        document.dispatchEvent(new CustomEvent(SHOW_TOAST_EVENT, {
            detail,
            cancelable: true,
        }));
    });
}

/**
 * initToasts starts the toasts extension. It renders toasts using the settings from
 * `piko.WithFrontendModule(piko.ModuleToasts, piko.ToastsConfig{...})` and registers the
 * `showToast` helper.
 *
 * @param pk - The Piko namespace instance.
 */
function initToasts(pk: typeof window.piko): void {
    installToasts(pk.getModuleConfig<ToastsConfig>('toasts'));
    registerHelpers(pk);
    console.debug('[piko/toasts] Extension loaded - helpers: showToast');
}

waitForPiko('toasts')
    .then(initToasts)
    .catch((error: unknown) => console.error(error instanceof Error ? error.message : error));

export {};

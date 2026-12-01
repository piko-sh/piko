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

import { afterEach, describe, expect, it, vi } from 'vitest';
import { installModalBehaviour, type ModalBehaviour, type ModalElement, type ModalHooks } from './modalBehaviour';

class FakeHooks implements ModalHooks {
    private readonly listeners = new Map<string, ((payload: unknown) => void)[]>();

    on<T = unknown>(event: 'modal:open' | 'modal:close', callback: (payload: T) => void): () => void {
        const list = this.listeners.get(event) ?? [];
        list.push(callback as (payload: unknown) => void);
        this.listeners.set(event, list);
        return () => this.listeners.set(event, list.filter((entry) => entry !== callback));
    }

    emit(event: string, payload: unknown): void {
        for (const listener of this.listeners.get(event) ?? []) {
            listener(payload);
        }
    }
}

function addModal(attrs: Record<string, string> = {}): {
    modal: ModalElement; close: ReturnType<typeof vi.fn>; backdrop: HTMLElement; content: HTMLElement;
} {
    const modal = document.createElement('div') as ModalElement;
    modal.setAttribute('modal', 'edit');
    modal.id = 'edit-modal';
    for (const [name, value] of Object.entries(attrs)) {
        modal.setAttribute(name, value);
    }
    const close = vi.fn(() => modal.removeAttribute('open'));
    modal.close = close;

    const backdrop = document.createElement('div');
    backdrop.setAttribute('modal-backdrop', '');
    const content = document.createElement('div');
    backdrop.appendChild(content);
    modal.appendChild(backdrop);
    document.body.appendChild(modal);
    return { modal, close, backdrop, content };
}

function pressEscape(target: EventTarget = document.body): void {
    target.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, composed: true }));
}

describe('installModalBehaviour', () => {
    let behaviour: ModalBehaviour | null = null;

    afterEach(() => {
        behaviour?.destroy();
        behaviour = null;
        document.body.innerHTML = '';
    });

    it('closes the open modal on Escape by default', () => {
        const { close } = addModal({ open: '' });
        behaviour = installModalBehaviour(null, null);

        pressEscape();
        expect(close).toHaveBeenCalledTimes(1);
    });

    it('ignores Escape when no modal is open', () => {
        const { close } = addModal();
        behaviour = installModalBehaviour(null, null);

        pressEscape();
        expect(close).not.toHaveBeenCalled();
    });

    it('closes the modal the core opened most recently first', () => {
        const hooks = new FakeHooks();
        const first = addModal({ open: '' });
        const second = addModal({ open: '' });
        second.modal.id = 'second-modal';
        first.modal.parentElement?.appendChild(first.modal);
        behaviour = installModalBehaviour({}, hooks);

        hooks.emit('modal:open', { modalId: 'edit-modal' });
        hooks.emit('modal:open', { modalId: 'second-modal' });
        pressEscape();

        expect(second.close).toHaveBeenCalledTimes(1);
        expect(first.close).not.toHaveBeenCalled();
    });

    it('does not count a tracked modal as open once it loses its open attribute', () => {
        const hooks = new FakeHooks();
        const { modal, close } = addModal({ open: '' });
        behaviour = installModalBehaviour({}, hooks);

        hooks.emit('modal:open', { modalId: 'edit-modal' });
        modal.removeAttribute('open');
        pressEscape();

        expect(close).not.toHaveBeenCalled();
    });

    it('counts a tracked modal as open through its open property', () => {
        const hooks = new FakeHooks();
        const { modal, close } = addModal();
        modal.open = true;
        behaviour = installModalBehaviour({}, hooks);

        hooks.emit('modal:open', { modalId: 'edit-modal' });
        pressEscape();

        expect(close).toHaveBeenCalledTimes(1);
    });

    it('stops tracking a modal after the core reports it closed', () => {
        const hooks = new FakeHooks();
        const first = addModal({ open: '' });
        const second = addModal({ open: '' });
        second.modal.id = 'second-modal';
        first.modal.parentElement?.appendChild(first.modal);
        behaviour = installModalBehaviour({}, hooks);

        hooks.emit('modal:open', { modalId: 'edit-modal' });
        hooks.emit('modal:close', { modalId: 'edit-modal' });
        pressEscape();

        expect(first.close).toHaveBeenCalledTimes(1);
        expect(second.close).not.toHaveBeenCalled();
    });

    it('lets Escape through when disableCloseOnEscape is set and the tracked modal has closed', () => {
        const hooks = new FakeHooks();
        const { modal } = addModal({ open: '' });
        const pageHandler = vi.fn();
        document.body.addEventListener('keydown', pageHandler);
        behaviour = installModalBehaviour({ disableCloseOnEscape: true }, hooks);

        hooks.emit('modal:open', { modalId: 'edit-modal' });
        modal.removeAttribute('open');
        pressEscape(document.body);
        document.body.removeEventListener('keydown', pageHandler);

        expect(pageHandler).toHaveBeenCalledTimes(1);
    });

    it('drops tracked modals that leave the document', () => {
        const hooks = new FakeHooks();
        const removed = addModal({ open: '' });
        behaviour = installModalBehaviour({}, hooks);
        hooks.emit('modal:open', { modalId: 'edit-modal' });
        removed.modal.remove();

        const remaining = addModal({ open: '' });
        remaining.modal.id = 'remaining-modal';
        hooks.emit('modal:open', { modalId: 'missing-modal' });
        pressEscape();

        expect(removed.close).not.toHaveBeenCalled();
        expect(remaining.close).toHaveBeenCalledTimes(1);
    });

    it('ignores hook payloads that name no modal or an invalid selector', () => {
        const hooks = new FakeHooks();
        const { close } = addModal({ open: '' });
        behaviour = installModalBehaviour({}, hooks);

        hooks.emit('modal:open', {});
        hooks.emit('modal:open', { modalId: '[[invalid' });
        hooks.emit('modal:close', { modalId: '[modal="edit"]' });
        pressEscape();

        expect(close).toHaveBeenCalledTimes(1);
    });

    it('keeps the modal open and blocks Escape when disableCloseOnEscape is set', () => {
        const { modal, close } = addModal({ open: '' });
        const ownHandler = vi.fn();
        modal.addEventListener('keydown', ownHandler);
        behaviour = installModalBehaviour({ disableCloseOnEscape: true }, null);

        pressEscape(modal);
        expect(close).not.toHaveBeenCalled();
        expect(ownHandler).not.toHaveBeenCalled();
    });

    it('closes the modal on a backdrop click by default', () => {
        const { backdrop, close } = addModal({ open: '' });
        behaviour = installModalBehaviour(null, null);

        backdrop.click();
        expect(close).toHaveBeenCalledTimes(1);
    });

    it('does not close on a click inside the modal content', () => {
        const { content, close } = addModal({ open: '' });
        behaviour = installModalBehaviour(null, null);

        content.click();
        expect(close).not.toHaveBeenCalled();
    });

    it('keeps the modal open and blocks the backdrop click when disableCloseOnBackdrop is set', () => {
        const { backdrop, close } = addModal({ open: '' });
        const ownHandler = vi.fn();
        backdrop.addEventListener('click', ownHandler);
        behaviour = installModalBehaviour({ disableCloseOnBackdrop: true }, null);

        backdrop.click();
        expect(close).not.toHaveBeenCalled();
        expect(ownHandler).not.toHaveBeenCalled();
    });

    it('removes the open attribute when the modal has no close method', () => {
        const modal = document.createElement('div');
        modal.setAttribute('modal', 'plain');
        modal.setAttribute('open', 'true');
        document.body.appendChild(modal);
        behaviour = installModalBehaviour(null, null);

        pressEscape();
        expect(modal.hasAttribute('open')).toBe(false);
    });

    it('stops listening after destroy', () => {
        const { close } = addModal({ open: '' });
        behaviour = installModalBehaviour(null, null);
        behaviour.destroy();
        behaviour = null;

        pressEscape();
        expect(close).not.toHaveBeenCalled();
    });
});

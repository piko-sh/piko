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

import {describe, expect, it} from 'vitest';
import * as fs from 'fs';
import * as path from 'path';
import {piko} from '@/pk/namespace';

const IDE_TYPINGS_PATH = path.resolve(__dirname, '../../../../internal/typegen/typegen_frontend/built/piko-ide.d.ts');

function pikoNamespaceBody(source: string): string {
    const start = source.indexOf('namespace piko {');
    expect(start).toBeGreaterThan(-1);
    let depth = 0;
    for (let index = source.indexOf('{', start); index < source.length; index++) {
        if (source[index] === '{') {
            depth++;
        } else if (source[index] === '}') {
            depth--;
            if (depth === 0) {
                return source.slice(start, index);
            }
        }
    }
    throw new Error('unterminated piko namespace');
}

function nestedNamespaceBody(body: string, name: string): string {
    const start = body.search(new RegExp(`namespace ${name} \\{`));
    if (start < 0) {
        return '';
    }
    let depth = 0;
    for (let index = body.indexOf('{', start); index < body.length; index++) {
        if (body[index] === '{') {
            depth++;
        } else if (body[index] === '}') {
            depth--;
            if (depth === 0) {
                return body.slice(start, index);
            }
        }
    }
    return '';
}

function declares(body: string, name: string): boolean {
    return new RegExp(`(const|function|namespace) ${name}\\b`).test(body);
}

describe('piko-ide.d.ts', () => {
    const source = fs.readFileSync(IDE_TYPINGS_PATH, 'utf-8');
    const body = pikoNamespaceBody(source);

    it('lists every hook event in HookEventType', () => {
        const typeStart = source.indexOf('declare type HookEventType');
        const typeText = source.slice(typeStart, source.indexOf(';', typeStart));
        const missing = Object.values(piko.hooks.events).filter((event) => !typeText.includes(`'${event}'`));
        expect(missing).toEqual([]);
    });
    const publicMembers = Object.keys(piko).filter((name) => !name.startsWith('_'));

    it('declares every public member of the runtime piko namespace', () => {
        const missing = publicMembers.filter((name) => !declares(body, name));
        expect(missing).toEqual([]);
    });

    it('declares every function of the runtime sub-namespaces', () => {
        const missing: string[] = [];
        for (const name of publicMembers) {
            const member = (piko as unknown as Record<string, unknown>)[name];
            if (typeof member !== 'object' || member === null || name === 'bus') {
                continue;
            }
            const nested = nestedNamespaceBody(body, name);
            for (const key of Object.keys(member).filter((entry) => !entry.startsWith('_'))) {
                if (!declares(nested, key)) {
                    missing.push(`${name}.${key}`);
                }
            }
        }
        expect(missing).toEqual([]);
    });
});

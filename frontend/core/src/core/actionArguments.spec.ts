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
import {
    ActionQueryEncodingError,
    MAX_QUERY_ARGUMENT_DEPTH,
    MAX_QUERY_ARGUMENTS,
    MAX_QUERY_URL_LENGTH,
    buildQueryURL,
    marshalActionArgs
} from '@/core/actionArguments';

const BASE_URL = '/_piko/actions/resource.Fetch';

function queryOf(url: string): Array<[string, string]> {
    return Array.from(new URL(url, 'http://localhost').searchParams.entries());
}

describe('marshalActionArgs', () => {
    it('returns an empty object for no arguments', () => {
        expect(marshalActionArgs([])).toEqual({});
    });

    it('copies a single object argument', () => {
        const argument = {id: 1};
        const marshalled = marshalActionArgs([argument]);

        expect(marshalled).toEqual({id: 1});
        expect(marshalled).not.toBe(argument);
    });

    it('keys positional arguments by index under args', () => {
        expect(marshalActionArgs(['a', 2])).toEqual({args: {'0': 'a', '1': 2}});
    });
});

describe('buildQueryURL', () => {
    it('returns the URL unchanged when there is nothing to send', () => {
        expect(buildQueryURL('resource.Fetch', BASE_URL, [], null)).toBe(BASE_URL);
    });

    it('encodes nested objects with quoted paths and arrays with indexes', () => {
        const url = buildQueryURL('resource.Fetch', BASE_URL, [{
            id: 'a b',
            address: {city: 'London', lines: ['1 High St', 'Flat 2']},
            items: [{sku: 'x', qty: 2}],
            active: true,
            big: 10n
        }], null);

        expect(queryOf(url)).toEqual([
            ['id', 'a b'],
            ["address['city']", 'London'],
            ["address['lines'][0]", '1 High St'],
            ["address['lines'][1]", 'Flat 2'],
            ["items[0]['sku']", 'x'],
            ["items[0]['qty']", '2'],
            ['active', 'true'],
            ['big', '10']
        ]);
    });

    it('quotes every nested key so map keys bind', () => {
        const url = buildQueryURL('resource.Fetch', BASE_URL, [{labels: {'en-GB': 'Colour', '2': 'two'}}], null);

        expect(queryOf(url)).toEqual([
            ["labels['2']", 'two'],
            ["labels['en-GB']", 'Colour']
        ]);
    });

    it('encodes scalar positional arguments under args with quoted indexes', () => {
        const url = buildQueryURL('resource.Fetch', BASE_URL, ['first', 2], null);

        expect(queryOf(url)).toEqual([["args['0']", 'first'], ["args['1']", '2']]);
    });

    it.each([
        ['an object', ['first', {nested: true}], 1],
        ['a list first', [['a'], 'b'], 0],
        ['a list among several', ['first', ['a']], 1],
    ])('rejects %s in positional arguments', (_name, args, index) => {
        expect(() => buildQueryURL('resource.Fetch', BASE_URL, args, null))
            .toThrow(`takes several arguments and argument ${index} is an object or list`);
    });

    it('accepts a date among positional arguments', () => {
        const url = buildQueryURL('resource.Fetch', BASE_URL, ['a', new Date('2026-01-02T00:00:00.000Z')], null);

        expect(queryOf(url)).toEqual([["args['0']", 'a'], ["args['1']", '2026-01-02T00:00:00.000Z']]);
    });

    it('leaves out values JSON would drop and encodes toJSON results', () => {
        const url = buildQueryURL('resource.Fetch', BASE_URL, [{
            missing: undefined,
            empty: null,
            notANumber: Number.NaN,
            callback: () => 'x',
            when: new Date('2026-01-02T03:04:05.000Z')
        }], null);

        expect(queryOf(url)).toEqual([['when', '2026-01-02T03:04:05.000Z']]);
    });

    it('adds the CSRF ephemeral token without counting it as an argument value', () => {
        const fields = Object.fromEntries(Array.from({length: MAX_QUERY_ARGUMENTS}, (_, index) => [`f${index}`, 'v']));

        const url = buildQueryURL('resource.Fetch', `${BASE_URL}?x=1`, [fields], 'token');

        expect(url.startsWith(`${BASE_URL}?x=1&`)).toBe(true);
        expect(new URL(url, 'http://localhost').searchParams.get('_csrf_ephemeral_token')).toBe('token');
    });

    it.each([
        ['a file', [{upload: new File(['x'], 'a.txt')}], 'upload'],
        ['a blob', [{upload: new Blob(['x'])}], 'upload'],
        ['form data', [new FormData()], 'argument 0'],
        ['a nested file', [{items: [{upload: new File(['x'], 'a.txt')}]}], "items[0]['upload']"]
    ])('rejects %s', (_name, args, path) => {
        expect(() => buildQueryURL('resource.Fetch', BASE_URL, args, null))
            .toThrow(new ActionQueryEncodingError(
                `Action "resource.Fetch" has a file or form data argument at "${path}", ` +
                'which a GET or HEAD request cannot carry. Use POST for this action.'
            ));
    });

    it('rejects more argument values than the server accepts', () => {
        const fields = Object.fromEntries(Array.from({length: MAX_QUERY_ARGUMENTS + 1}, (_, index) => [`f${index}`, 'v']));

        expect(() => buildQueryURL('resource.Fetch', BASE_URL, [fields], null)).toThrow(ActionQueryEncodingError);
        expect(() => buildQueryURL('resource.Fetch', BASE_URL, [fields], null)).toThrow(/more than 1000 argument values/);
    });

    it('rejects a URL longer than the limit', () => {
        expect(() => buildQueryURL('resource.Fetch', BASE_URL, [{text: 'x'.repeat(MAX_QUERY_URL_LENGTH)}], null))
            .toThrow(/character URL to send its arguments/);
    });

    it('rejects arguments nested past the depth limit', () => {
        let nested: Record<string, unknown> = {leaf: 'v'};
        for (let level = 0; level <= MAX_QUERY_ARGUMENT_DEPTH; level++) {
            nested = {child: nested};
        }

        expect(() => buildQueryURL('resource.Fetch', BASE_URL, [nested], null)).toThrow(/nested more than 32 levels/);
    });

    it('rejects a self-referencing argument instead of looping', () => {
        const cyclic: Record<string, unknown> = {};
        cyclic.self = cyclic;

        expect(() => buildQueryURL('resource.Fetch', BASE_URL, [cyclic], null)).toThrow(ActionQueryEncodingError);
    });

    it('rejects a key the quoted index syntax cannot hold', () => {
        expect(() => buildQueryURL('resource.Fetch', BASE_URL, [{labels: {"it's": 'v'}}], null))
            .toThrow(/key containing a quote or backslash under "labels"/);
    });
});

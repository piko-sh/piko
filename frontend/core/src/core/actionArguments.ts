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
 * MAX_QUERY_ARGUMENTS limits the encoded argument pairs, excluding the ephemeral CSRF
 * token.
 */
export const MAX_QUERY_ARGUMENTS = 1000;

/** MAX_QUERY_URL_LENGTH limits a GET or HEAD request URL in UTF-16 code units. */
export const MAX_QUERY_URL_LENGTH = 8192;

/**
 * MAX_QUERY_ARGUMENT_DEPTH limits the nesting of objects and arrays in query arguments.
 */
export const MAX_QUERY_ARGUMENT_DEPTH = 32;

/** CSRF_EPHEMERAL_TOKEN_KEY names the query parameter excluded from action binding. */
const CSRF_EPHEMERAL_TOKEN_KEY = '_csrf_ephemeral_token';

/** UNQUOTABLE_KEY_PATTERN matches characters the binder cannot quote in a member path. */
const UNQUOTABLE_KEY_PATTERN = /['\\]/u;

/**
 * ActionQueryEncodingError identifies action arguments that cannot go in a query string.
 */
export class ActionQueryEncodingError extends Error {
    /**
     * constructor records why the action arguments could not be encoded.
     *
     * @param message - Explains which arguments could not be encoded and why.
     */
    constructor(message: string) {
        super(message);
        this.name = 'ActionQueryEncodingError';
    }
}

/**
 * QueryEncoding tracks the query parameters and the number that count towards the limit.
 */
interface QueryEncoding {
    /** params stores the encoded parameters in argument order. */
    params: URLSearchParams;
    /** count tracks argument pairs other than the ephemeral CSRF token. */
    count: number;
    /** actionName identifies the action in encoding errors. */
    actionName: string;
}

/**
 * appendParameter appends one encoded parameter and enforces the pair limit.
 *
 * @param encoding - The encoding state.
 * @param key - The parameter name.
 * @param value - The parameter value.
 */
function appendParameter(encoding: QueryEncoding, key: string, value: string): void {
    if (key !== CSRF_EPHEMERAL_TOKEN_KEY) {
        encoding.count++;
    }
    if (encoding.count > MAX_QUERY_ARGUMENTS) {
        throw new ActionQueryEncodingError(
            `Action "${encoding.actionName}" has more than ${MAX_QUERY_ARGUMENTS} argument values, ` +
            'which is the most a GET or HEAD request can carry. Use POST for this action.'
        );
    }
    encoding.params.append(key, value);
}

/**
 * memberPath builds the path of an object member in the binder's quoted index syntax,
 * such as `address['city']`, which binds both struct fields and map keys.
 *
 * @param encoding - The encoding state.
 * @param prefix - The path of the parent object.
 * @param key - The member key.
 * @returns The member's path.
 */
function memberPath(encoding: QueryEncoding, prefix: string, key: string): string {
    if (UNQUOTABLE_KEY_PATTERN.test(key)) {
        throw new ActionQueryEncodingError(
            `Action "${encoding.actionName}" has an argument key containing a quote or backslash ` +
            `under "${prefix}", which a GET or HEAD request cannot carry. Use POST for this action.`
        );
    }
    return `${prefix}['${key}']`;
}

/**
 * leafText converts a query argument to text and returns null for unsupported values.
 *
 * @param value - The leaf value.
 * @returns The value's text, or null when the value is left out.
 */
function leafText(value: unknown): string | null {
    switch (typeof value) {
        case 'string':
            return value;
        case 'number':
            return Number.isFinite(value) ? String(value) : null;
        case 'boolean':
        case 'bigint':
            return String(value);
        default:
            return null;
    }
}

/**
 * rejectBodyOnlyValue rejects values that only a request body can carry.
 *
 * @param encoding - The encoding state.
 * @param path - The value's path, used in the error message.
 * @param value - The value to check.
 */
function rejectBodyOnlyValue(encoding: QueryEncoding, path: string, value: unknown): void {
    if (value instanceof Blob || value instanceof FormData) {
        throw new ActionQueryEncodingError(
            `Action "${encoding.actionName}" has a file or form data argument at "${path}", ` +
            'which a GET or HEAD request cannot carry. Use POST for this action.'
        );
    }
}

/**
 * encodeValue appends scalar values under their binding paths. Object members use quoted
 * keys and arrays use numeric indices. Objects with toJSON use its result. Null,
 * undefined, functions, symbols and non-finite numbers contribute no parameter.
 *
 * @param encoding - The encoding state.
 * @param path - The value's path.
 * @param value - The value to encode.
 * @param depth - How deeply the value is nested.
 */
function encodeValue(encoding: QueryEncoding, path: string, value: unknown, depth: number): void {
    if (value === null || value === undefined) {
        return;
    }
    rejectBodyOnlyValue(encoding, path, value);
    if (typeof value !== 'object') {
        const text = leafText(value);
        if (text !== null) {
            appendParameter(encoding, path, text);
        }
        return;
    }
    if (depth >= MAX_QUERY_ARGUMENT_DEPTH) {
        throw new ActionQueryEncodingError(
            `Action "${encoding.actionName}" has arguments nested more than ${MAX_QUERY_ARGUMENT_DEPTH} levels ` +
            `deep at "${path}". Flatten the arguments or use POST for this action.`
        );
    }
    const serialisable = value as {toJSON?: () => unknown};
    if (typeof serialisable.toJSON === 'function') {
        encodeValue(encoding, path, serialisable.toJSON(), depth + 1);
        return;
    }
    if (Array.isArray(value)) {
        value.forEach((item, index) => encodeValue(encoding, `${path}[${index}]`, item, depth + 1));
        return;
    }
    for (const [key, child] of Object.entries(value as Record<string, unknown>)) {
        encodeValue(encoding, memberPath(encoding, path, key), child, depth + 1);
    }
}

/**
 * rejectNestedPositionalArgs rejects positional arguments that hold objects or arrays,
 * which an action with several parameters cannot bind from a query string.
 *
 * @param actionName - The action name, used in the error message.
 * @param args - The action arguments.
 */
function rejectNestedPositionalArgs(actionName: string, args: unknown[]): void {
    if (args.length === 1 && typeof args[0] === 'object' && args[0] !== null) {
        return;
    }
    const nestedIndex = args.findIndex((arg) =>
        typeof arg === 'object' && arg !== null && typeof (arg as {toJSON?: unknown}).toJSON !== 'function');
    if (nestedIndex !== -1) {
        throw new ActionQueryEncodingError(
            `Action "${actionName}" takes several arguments and argument ${nestedIndex} is an object or list, ` +
            'which a GET or HEAD request cannot bind. Pass a single input object or use POST for this action.'
        );
    }
}

/**
 * marshalActionArgs copies the top-level fields of a single non-null object. It returns
 * an empty object for no arguments and groups positional arguments under `args`
 * otherwise.
 *
 * @param args - The action arguments to marshal.
 * @returns The argument object to send.
 */
export function marshalActionArgs(args: unknown[]): Record<string, unknown> {
    if (args.length === 0) {
        return {};
    }
    if (args.length === 1 && typeof args[0] === 'object' && args[0] !== null) {
        return {...(args[0] as Record<string, unknown>)};
    }
    return {args: Object.fromEntries(args.map((value, index) => [String(index), value]))};
}

/**
 * buildQueryURL appends GET or HEAD arguments and an optional ephemeral CSRF token to the
 * URL. Member paths such as `address['city']` and array indices such as `tags[0]` match
 * the server's binder.
 *
 * @param actionName - The action name, used in error messages.
 * @param url - The action URL, which may already have a query string.
 * @param args - The action arguments.
 * @param ephemeralToken - The CSRF ephemeral token, or null when there is none.
 * @returns The URL with the arguments appended.
 * @throws ActionQueryEncodingError for files, blobs, form data, unsupported positional
 * objects, unquotable member keys or a query that exceeds the pair, depth or URL limit.
 */
export function buildQueryURL(actionName: string, url: string, args: unknown[], ephemeralToken: string | null): string {
    const encoding: QueryEncoding = {params: new URLSearchParams(), count: 0, actionName};
    args.forEach((arg, index) => rejectBodyOnlyValue(encoding, `argument ${index}`, arg));
    rejectNestedPositionalArgs(actionName, args);
    const queryArgs = marshalActionArgs(args);
    if (ephemeralToken) {
        queryArgs[CSRF_EPHEMERAL_TOKEN_KEY] = ephemeralToken;
    }
    for (const [key, value] of Object.entries(queryArgs)) {
        encodeValue(encoding, key, value, 0);
    }

    const query = encoding.params.toString();
    const fullURL = query === '' ? url : url + (url.includes('?') ? '&' : '?') + query;
    if (fullURL.length > MAX_QUERY_URL_LENGTH) {
        throw new ActionQueryEncodingError(
            `Action "${actionName}" needs a ${fullURL.length} character URL to send its arguments, more than ` +
            `the ${MAX_QUERY_URL_LENGTH} a GET or HEAD request may use. Use POST for this action.`
        );
    }
    return fullURL;
}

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

import { describe, expect, it } from 'vitest';
import {
  ApiNotAvailableError,
  GoRuntimeError,
  LoaderError,
  TimeoutError,
  WasmBinaryLoadError,
  WasmExecLoadError,
} from './errors';

describe('loader errors', () => {
  const cause = new Error('underlying');

  it.each([
    ['WasmExecLoadError', new WasmExecLoadError('exec', cause), 'WASM_EXEC_LOAD_ERROR', cause],
    ['WasmBinaryLoadError', new WasmBinaryLoadError('binary', cause), 'WASM_BINARY_LOAD_ERROR', cause],
    ['GoRuntimeError', new GoRuntimeError('runtime'), 'GO_RUNTIME_ERROR', undefined],
    ['TimeoutError', new TimeoutError('timeout'), 'TIMEOUT_ERROR', undefined],
    ['ApiNotAvailableError', new ApiNotAvailableError('api'), 'API_NOT_AVAILABLE', undefined],
  ])('%s carries its name, code and cause', (name, error, code, expectedCause) => {
    expect(error).toBeInstanceOf(LoaderError);
    expect(error).toBeInstanceOf(Error);
    expect(error.name).toBe(name);
    expect(error.code).toBe(code);
    expect((error as { cause?: Error }).cause).toBe(expectedCause);
  });

  it('keeps the message and code of a base loader error', () => {
    const error = new LoaderError('failed', 'CUSTOM');

    expect(error.message).toBe('failed');
    expect(error.code).toBe('CUSTOM');
    expect(error.name).toBe('LoaderError');
  });
});

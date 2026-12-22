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

import { defineConfig } from 'vite';
import terser from '@rollup/plugin-terser';
import { READABLE_OUTPUT_OPTIONS } from '../../core/vite-readable-output.ts';
import etagPlugin from '../../core/vite-plugin-etag.ts';
import sriPlugin from '../../core/vite-plugin-sri.ts';
import sourceMapPlugin from '../../core/vite-plugin-source-map.ts';
import { compression } from 'vite-plugin-compression2';
import * as path from 'node:path';

/**
 * Property names the compiler writes into component code and that this runtime reads, or
 * the other way round. The runtime must use the same names as compiled code.
 */
const COMPILED_COMPONENT_PROPERTIES = [
  '_f', '_class', '_style', '_k', '_c', '_s', '_ref', '_type', '_memo', '_model', '_updateFormState',
];

/** Property names in server requests and responses. */
const SERVER_PROPERTIES = ['_csrf_ephemeral_token'];

/** Window properties that other bundles set and this runtime reads. */
const WINDOW_PROPERTIES = ['__piko_animation'];

/**
 * Names terser mangles and keeps in the minified build.
 *
 * Only names with one leading underscore are renamed. Names with two leading underscores
 * belong to the protocol between the runtime and other code, so they always keep their
 * names, even when a new one is not in the lists above.
 */
const MANGLE_OPTIONS = {
  toplevel: true,
  properties: {
    regex: /^_(?!_)/,
    reserved: [...COMPILED_COMPONENT_PROPERTIES, ...SERVER_PROPERTIES, ...WINDOW_PROPERTIES],
  },
};

export default defineConfig({
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, 'src')
    }
  },

  plugins: [
    compression({
      include: /\.(js|mjs)$/,
      threshold: 512,
      skipIfLargerOrEqual: true,
      algorithms: ['gzip'],
      filename: (pathStr) => {
        const ext = path.extname(pathStr);
        const base = path.basename(pathStr, ext);
        const dir = path.dirname(pathStr);
        return path.join(dir, `${base}${ext}.gz`);
      },
      compressionOptions: { level: 9 }
    }),
    compression({
      include: /\.(js|mjs)$/,
      threshold: 512,
      skipIfLargerOrEqual: true,
      algorithms: ['brotliCompress'],
      filename: (pathStr) => {
        const ext = path.extname(pathStr);
        const base = path.basename(pathStr, ext);
        const dir = path.dirname(pathStr);
        return path.join(dir, `${base}${ext}.br`);
      },
      compressionOptions: {}
    }),

    etagPlugin(),
    sriPlugin(),
    sourceMapPlugin(),
  ],

  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: ['./test/test-setup.ts'],
    include: [
      'src/**/*.spec.ts',
      'test/**/*.spec.ts',
    ],
    coverage: {
      provider: 'v8',
      all: true,
      include: ['src/**/*.ts'],
      exclude: [
        'test/**',
        '**/*.spec.ts',
        '**/index.ts'
      ]
    },
  },

  build: {
    outDir: '../../../internal/daemon/daemon_frontend/built',
    emptyOutDir: false,
    sourcemap: true,
    minify: false,

    lib: {
      formats: ['es'],
      entry: './src/main.ts',
      name: 'PPComponents',
      fileName: (format) => `ppframework.components.${format}.js`
    },

    rollupOptions: {
      external: [],
      output: [
        {
          format: 'es',
          entryFileNames: 'ppframework.components.es.js',
          plugins: [terser(READABLE_OUTPUT_OPTIONS)],
        },
        {
          format: 'es',
          entryFileNames: 'ppframework.components.min.es.js',
          plugins: [terser({
            compress: {
              defaults: true,
              passes: 4,
              pure_funcs: ['console.log', 'console.warn', 'console.info', 'console.debug'],
              pure_getters: true,
              unsafe: true,
              unsafe_arrows: true,
              unsafe_comps: true,
              unsafe_math: true,
              unsafe_methods: true,
              unsafe_proto: true,
              unsafe_undefined: true,
              reduce_vars: true,
              reduce_funcs: true,
              toplevel: true,
              hoist_props: true,
              join_vars: true,
              negate_iife: true,
              sequences: 500,
              inline: 3
            },
            mangle: MANGLE_OPTIONS,
            format: {
              comments: false
            }
          })],
        },
      ]
    }
  },
});

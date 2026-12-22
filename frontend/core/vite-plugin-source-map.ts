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

import { readFile, readdir, writeFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import { promisify } from 'node:util';
import { gzip } from 'node:zlib';
import type { Plugin } from 'vite';

const compress = promisify(gzip);

// Each package writes into the same directory. Wait for all bundle variants
// before packing the maps, including those shipped by independently built extensions.
export default function sourceMapPlugin(): Plugin {
    let outDir: string;
    return {
        name: 'piko-packed-source-maps',
        apply: 'build',
        configResolved(config) {
            outDir = resolve(config.root, config.build.outDir);
        },
        async closeBundle() {
            const files = await readdir(outDir);
            for (const name of files) {
                if (!name.endsWith('.map')) continue;
                const path = join(outDir, name);
                const packed = await compress(await readFile(path), { level: 9 });
                await writeFile(path + '.gz', packed);
            }
        },
    };
}

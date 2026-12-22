// Copyright 2026 PolitePixels Limited
// SPDX-License-Identifier: Apache-2.0
//
// node measure.mjs /absolute/path/to/chrome BASE_BUILT_DIR CANDIDATE_BUILT_DIR [--reverse]
// Each frame loads an unmodified pair of production bundles into a fresh JS realm.
import {spawn} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdtemp, readFile, rm} from 'node:fs/promises';
import {createServer} from 'node:http';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {once} from 'node:events';

const [chrome, baselineDir, candidateDir] = process.argv.slice(2);
if (!chrome || !baselineDir || !candidateDir) throw Error('Expected CHROME BASE_BUILT_DIR CANDIDATE_BUILT_DIR');
const files = new Map();
const sha256 = {};
for (const [name, dir] of Object.entries({baseline: baselineDir, candidate: candidateDir})) {
  sha256[name] = {};
  for (const module of ['core', 'components']) {
    const bytes = await readFile(join(dir, 'ppframework.' + module + '.min.es.js'));
    sha256[name][module] = createHash('sha256').update(bytes).digest('hex');
    files.set('/' + name + '/' + module + '.js', bytes);
  }
}

// This function executes in each iframe. Only the public component API is exercised.
async function setup() {
  await import('./core.js');
  const {PPElement, dom, makeReactive} = await import('./components.js');
  const trace = globalThis[Symbol.for('piko.debug.trace')];
  if (!trace || trace.isEnabled()) throw Error('Expected an installed, disabled tracer');

  let writes = 0;
  let renders = 0;
  const state = makeReactive({value: 0}, {scheduleRender() { writes++; }});
  class Probe extends PPElement {
    constructor() {
      super();
      this.init({state: {}});
    }
    renderVDOM() {
      renders++;
      return dom.cmt('probe', 'probe');
    }
  }
  customElements.define('trace-off-probe', Probe);
  const element = document.createElement('trace-off-probe');
  document.body.append(element);
  await Promise.resolve();
  return async function measure(operation, iterations) {
    const beforeWrites = writes;
    const beforeRenders = renders;
    let start;
    let elapsed;
    if (operation === 'makeReactive.set') {
      let next = state.value;
      start = performance.now();
      for (let i = 0; i < iterations; i++) state.value = ++next;
      elapsed = performance.now() - start;
      if (writes - beforeWrites !== iterations) throw Error('Reactive writes did not schedule render');
    } else if (operation === 'RenderScheduler.scheduleRender') {
      element.scheduleRender();
      start = performance.now();
      for (let i = 0; i < iterations; i++) element.scheduleRender();
      elapsed = performance.now() - start;
      await Promise.resolve();
      if (renders - beforeRenders !== 1) throw Error('Scheduled renders did not coalesce');
    } else {
      start = performance.now();
      for (let i = 0; i < iterations; i++) element.render();
      elapsed = performance.now() - start;
      if (renders - beforeRenders !== iterations) throw Error('Synchronous renders did not complete');
    }
    if (trace.isEnabled() || elapsed <= 0) throw Error('Invalid measurement');
    return elapsed * 1e6 / iterations;
  };
}

async function run(frameOrder) {
  const frames = Object.fromEntries(await Promise.all(frameOrder.map(name => new Promise((resolve, reject) => {
    const frame = document.createElement('iframe');
    frame.onload = () => frame.contentWindow.ready.then(measure => resolve([name, measure]), reject);
    frame.src = '/' + name + '/frame';
    document.body.append(frame);
  }))));
  const operations = {'makeReactive.set': 250000, 'RenderScheduler.scheduleRender': 500000, 'RenderScheduler.render': 40000};
  const samples = [];
  for (const [operation, iterations] of Object.entries(operations)) {
    for (let round = -4; round < 15; round++) {
      const order = round % 2 === 0 ? frameOrder : frameOrder.toReversed();
      const pair = {};
      for (const name of order) pair[name] = await frames[name](operation, iterations);
      if (round >= 0) samples.push({operation, iterations, ...pair});
    }
  }
  return {browser: navigator.userAgent, frameOrder, samples};
}

const frameOrder = process.argv[5] === '--reverse' ? ['candidate', 'baseline'] : ['baseline', 'candidate'];
const controller = '<!doctype html><body><script type="module">(' + run + ')(' + JSON.stringify(frameOrder) + ').then(result => fetch("/result",{method:"POST",body:JSON.stringify(result)}), error => fetch("/result",{method:"POST",body:JSON.stringify({error:String(error.stack || error)})}));</script>';
const fixture = '<!doctype html><body><script type="module">window.ready = (' + setup + ')();</script>';
let resolveResult, rejectResult;
const result = new Promise((resolve, reject) => { resolveResult = resolve; rejectResult = reject; });
const server = createServer(async (request, response) => {
  if (request.method === 'POST' && request.url === '/result') {
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    try { resolveResult(JSON.parse(Buffer.concat(chunks).toString('utf8'))); } catch (error) { rejectResult(error); }
    response.end();
    return;
  }
  const js = files.get(request.url);
  if (js) {
    response.setHeader('Content-Type', 'text/javascript');
    response.end(js);
  } else if (request.url === '/' || ['/baseline/frame', '/candidate/frame'].includes(request.url)) {
    response.setHeader('Content-Type', 'text/html');
    response.end(request.url === '/' ? controller : fixture);
  } else {
    response.writeHead(404);
    response.end();
  }
});
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const profile = await mkdtemp(join(tmpdir(), 'piko-trace-bench-'));
const child = spawn(chrome, ['--headless', '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage',
  '--disable-background-networking', '--no-first-run', '--user-data-dir=' + profile,
  'http://127.0.0.1:' + server.address().port], {stdio: 'ignore'});
child.on('error', rejectResult);
const exited = once(child, 'exit');
exited.then(([code]) => rejectResult(Error('Chrome exited with ' + code)), rejectResult);
const timer = setTimeout(() => rejectResult(Error('Browser timed out after 90 seconds')), 90000);
try {
  const data = await result;
  if (data.error) throw Error(data.error);
  function median(values) { return values.sort((a, b) => a - b)[Math.floor(values.length / 2)]; }
  const nsPerOp = {};
  for (const operation of new Set(data.samples.map(sample => sample.operation))) {
    const pairs = data.samples.filter(sample => sample.operation === operation);
    nsPerOp[operation] = {
      baseline: median(pairs.map(pair => pair.baseline)),
      candidate: median(pairs.map(pair => pair.candidate)),
      pairedDelta: median(pairs.map(pair => pair.candidate - pair.baseline)),
    };
  }
  process.stdout.write(JSON.stringify({...data, sha256, nsPerOp}, null, 2) + '\n');
} finally {
  clearTimeout(timer);
  child.kill('SIGTERM');
  await exited;
  server.closeAllConnections();
  server.close();
  await rm(profile, {recursive: true, force: true, maxRetries: 3});
}

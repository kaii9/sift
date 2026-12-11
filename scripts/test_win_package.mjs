// Run on Windows after scripts/build_win.ps1. The only HTTP and CDP traffic is loopback.
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { createHash } from 'node:crypto';
import { createServer } from 'node:http';
import { mkdtemp, readFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const appPath = path.resolve(process.argv[2]);
const appDir = path.dirname(appPath);
const temp = await mkdtemp(path.join(tmpdir(), 'sift-package-'));
const fixture = Buffer.from('Sift package smoke test\n');
const server = createServer((request, response) => {
  response.setHeader('Content-Length', fixture.length);
  response.end(request.method === 'HEAD' ? undefined : fixture);
}).listen(0, '127.0.0.1');
await once(server, 'listening');

// Reserve an available port for WebView2, then let WebView2 bind it.
const reservation = createServer().listen(0, '127.0.0.1');
await once(reservation, 'listening');
const debugPort = reservation.address().port;
await new Promise((resolve) => reservation.close(resolve));

const env = { ...process.env };
for (const key of Object.keys(env)) {
  if (/^(path|.*_proxy)$/i.test(key)) delete env[key];
}
env.Path = `${env.SystemRoot}\\System32;${env.SystemRoot}`;
env.VIDEODL_DATA_DIR = temp;
env.WEBVIEW2_USER_DATA_FOLDER = path.join(temp, 'webview');
env.WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS = `--remote-debugging-port=${debugPort}`;

const app = spawn(appPath, { cwd: temp, env, stdio: 'ignore' });
let socket;
const samePath = (actual, expected) => path.normalize(actual || '').toLowerCase() === path.normalize(expected).toLowerCase();

async function waitFor(predicate, description) {
  const end = Date.now() + 45_000;
  while (Date.now() < end) {
    const result = await predicate();
    if (result) return result;
    await delay(350);
  }
  throw new Error(`Timed out waiting for ${description}`);
}

try {
  const page = await waitFor(async () => {
    if (app.exitCode !== null) throw new Error(`Sift exited early (${app.exitCode})`);
    try {
      const list = await (await fetch(`http://127.0.0.1:${debugPort}/json/list`, { signal: AbortSignal.timeout(1000) })).json();
      return list.find((target) => target.type === 'page' && target.url.includes('tauri.localhost'));
    } catch {
      return null;
    }
  }, 'the installed WebView');
  socket = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true });
    socket.addEventListener('error', reject, { once: true });
  });

  let nextId = 0;
  function evaluate(expression) {
    const id = ++nextId;
    return new Promise((resolve, reject) => {
      const timeout = setTimeout(() => {
        socket.removeEventListener('message', receive);
        reject(new Error(`WebView command timed out (${id})`));
      }, 12_000);
      function receive(event) {
        const message = JSON.parse(event.data);
        if (message.id !== id) return;
        clearTimeout(timeout);
        socket.removeEventListener('message', receive);
        if (message.error || message.result?.exceptionDetails) {
          reject(new Error(JSON.stringify(message.error || message.result.exceptionDetails)));
        } else {
          resolve(message.result?.result?.value);
        }
      }
      socket.addEventListener('message', receive);
      socket.send(JSON.stringify({ id, method: 'Runtime.evaluate', params: { expression, awaitPromise: true, returnByValue: true } }));
    });
  }

  function invoke(command, args = {}) {
    return evaluate(`window.__TAURI_INTERNALS__?.invoke(${JSON.stringify(command)}, ${JSON.stringify(args)})`);
  }

  await waitFor(async () => (await invoke('engine_status'))?.readyPayload, 'the bundled engine');
  const paths = await invoke('media_rpc', { method: 'runtimeStatus', timeoutSecs: 10 });
  const tools = {
    enginePath: ['sift-engine.exe'],
    ytDlpPath: ['yt-dlp', 'yt-dlp.exe'],
    ffmpegPath: ['ffmpeg', 'ffmpeg.exe'],
    ffprobePath: ['ffmpeg', 'ffprobe.exe'],
    quickjsPath: ['qjs.exe'],
  };
  for (const [key, segments] of Object.entries(tools)) {
    const expected = path.join(appDir, ...segments);
    assert(samePath(paths[key], expected), `${key}: ${paths[key]} (expected ${expected})`);
    const bytes = await readFile(expected);
    console.log(`${expected} ${bytes.length} bytes sha256=${createHash('sha256').update(bytes).digest('hex')}`);
    if (key === 'enginePath') continue;
    const args = key === 'quickjsPath' ? ['-e', 'console.log(42)'] :
      [key === 'ytDlpPath' ? '--version' : '-version'];
    execFileSync(expected, args, { env, cwd: temp, timeout: 15_000 });
  }

  const url = `http://127.0.0.1:${server.address().port}/fixture.zip`;
  const added = await invoke('pan_rpc', { method: 'addDirect', params: { urls: [url], saveDir: temp } });
  assert.equal(added.added?.length, 1, JSON.stringify(added));
  const task = await waitFor(async () => {
    const list = await invoke('pan_rpc', { method: 'listTasks' });
    const match = list.find((entry) => entry.id === added.added[0].id);
    if (match?.status === 'failed') throw new Error(match.error);
    return match?.status === 'completed' && match;
  }, 'the local HTTP download');
  assert.deepEqual(await readFile(task.filePath), fixture);
  assert.equal(await invoke('media_rpc', { method: 'openPath', params: { path: path.dirname(task.filePath) } }), true);
  console.log('Installed host, bundled tools, and direct download OK.');
} finally {
  socket?.close();
  server.close();
  if (app.pid && app.exitCode === null) {
    execFileSync('taskkill.exe', ['/PID', String(app.pid), '/T', '/F'], { stdio: 'ignore' });
  }
}

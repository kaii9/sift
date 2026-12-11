// Run with the package-smoke feature enabled. Both the application state and
// the HTTP fixture are isolated from the build checkout and user data.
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
const reportPath = path.join(temp, 'result.json');

const env = { ...process.env };
for (const key of Object.keys(env)) {
  if (/^(path|.*_proxy)$/i.test(key)) delete env[key];
}
env.Path = `${env.SystemRoot}\\System32;${env.SystemRoot}`;
env.VIDEODL_DATA_DIR = temp;
env.WEBVIEW2_USER_DATA_FOLDER = path.join(temp, 'webview');
env.SIFT_PACKAGE_SMOKE = JSON.stringify({
  url: `http://127.0.0.1:${server.address().port}/fixture.zip`,
  download_dir: temp,
  report: reportPath,
});

const app = spawn(appPath, { cwd: temp, env, stdio: 'ignore' });
let launchError;
app.on('error', (error) => { launchError = error; });
const samePath = (actual, expected) => path.normalize(actual || '').toLowerCase() === path.normalize(expected).toLowerCase();

async function readReport() {
  const deadline = Date.now() + 60_000;
  while (Date.now() < deadline) {
    if (launchError) throw launchError;
    if (app.exitCode !== null) throw new Error(`Sift exited early (${app.exitCode})`);
    try {
      return JSON.parse(await readFile(reportPath, 'utf8'));
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
    await delay(250);
  }
  throw new Error('The installed application did not report a result after frontend startup');
}

try {
  const result = await readReport();
  assert(!result.error, result.error);
  const tools = {
    enginePath: ['sift-engine.exe'],
    ytDlpPath: ['yt-dlp', 'yt-dlp.exe'],
    ffmpegPath: ['ffmpeg', 'ffmpeg.exe'],
    ffprobePath: ['ffmpeg', 'ffprobe.exe'],
    quickjsPath: ['qjs.exe'],
  };
  for (const [key, segments] of Object.entries(tools)) {
    const expected = path.join(appDir, ...segments);
    assert(samePath(result.paths[key], expected), `${key}: ${result.paths[key]} (expected ${expected})`);
    const bytes = await readFile(expected);
    console.log(`${expected} ${bytes.length} bytes sha256=${createHash('sha256').update(bytes).digest('hex')}`);
    if (key === 'enginePath') continue;
    const args = key === 'quickjsPath' ? ['-e', 'console.log(42)'] :
      [key === 'ytDlpPath' ? '--version' : '-version'];
    execFileSync(expected, args, { env, cwd: temp, timeout: 15_000 });
  }
  assert.deepEqual(await readFile(result.file), fixture);
  console.log('Installed host, bundled tools, and direct download OK.');
} finally {
  server.close();
  if (app.pid && app.exitCode === null) {
    execFileSync('taskkill.exe', ['/PID', String(app.pid), '/T', '/F'], { stdio: 'ignore' });
  }
}

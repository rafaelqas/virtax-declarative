// A headless Chrome over its debugging pipe. No packages needed, Node 22 or later.
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
const chrome = process.env.CHROME || (process.platform === 'win32' ? 'C:/Program Files/Google/Chrome/Application/chrome.exe' : 'google-chrome');
export async function open(url, width, height, scale = 1) {
  const dir = mkdtempSync(join(tmpdir(), 'vd-'));
  const p = spawn(chrome, ['--headless=new', '--disable-gpu', '--remote-debugging-pipe', '--no-first-run', '--hide-scrollbars', '--allow-file-access-from-files', `--user-data-dir=${dir}`, 'about:blank'], { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] });
  let id = 0, buf = Buffer.alloc(0), session; const wait = new Map(), events = [];
  p.stdio[4].on('data', (d) => { buf = Buffer.concat([buf, d]); let i; while ((i = buf.indexOf(0)) >= 0) { const m = JSON.parse(buf.subarray(0, i)); buf = buf.subarray(i + 1); if (m.id) { const [ok, no] = wait.get(m.id); wait.delete(m.id); m.error ? no(new Error(m.error.message)) : ok(m.result); } else events.push(m); } });
  const send = (method, params = {}) => new Promise((ok, no) => { wait.set(++id, [ok, no]); p.stdio[3].write(JSON.stringify({ id, method, params, sessionId: session }) + '\0'); });
  const { targetInfos } = await send('Target.getTargets');
  session = (await send('Target.attachToTarget', { targetId: targetInfos.find((t) => t.type === 'page').targetId, flatten: true })).sessionId;
  await send('Page.enable'); await send('Runtime.enable');
  await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: scale, mobile: false });
  await send('Page.navigate', { url });
  while (!events.some((e) => e.method === 'Page.loadEventFired')) await new Promise((r) => setTimeout(r, 20));
  const run = async (expression) => { const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }); if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text); return r.result.value; };
  await run('document.fonts.ready.then(()=>1)');
  const shot = async (format = 'png', quality, tries = 5) => {
    try { return Buffer.from((await send('Page.captureScreenshot', { format, quality, optimizeForSpeed: true })).data, 'base64'); }
    catch (e) { if (tries < 2) throw e; await new Promise((r) => setTimeout(r, 200)); return shot(format, quality, tries - 1); }
  };
  const close = async () => { const gone = new Promise((r) => p.on('exit', r)); send('Browser.close').catch(() => {}); await gone; try { rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 }); } catch {} };
  return { run, shot, close, send };
}

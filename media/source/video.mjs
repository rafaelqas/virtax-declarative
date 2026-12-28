// node video.mjs CAST OUT.mp4 [workers]          the whole video, 1920x1080, 30 frames a second
// node video.mjs CAST DIR --stills 1,20,55       single frames, to check them
import { spawn } from 'node:child_process';
import { readFileSync, writeFileSync, mkdirSync, rmSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { join, dirname } from 'node:path';
import { open } from './browser.mjs';
const [cast, out, flag, list] = process.argv.slice(2), here = dirname(process.argv[1]), FPS = 30;
writeFileSync(join(here, 'cast.js'), 'const CAST = ' + JSON.stringify(readFileSync(cast, 'utf8').trim().split('\n').slice(1).map((l) => JSON.parse(l))) + ';\n');
const page = pathToFileURL(join(here, 'video.html')).href;
if (flag === '--stills') {
  mkdirSync(out, { recursive: true }); const b = await open(page, 1920, 1080);
  for (const t of list.split(',')) { await b.run(`frame(${t})`); writeFileSync(join(out, `t${t.padStart(6, '0')}.jpg`), await b.shot('jpeg', 80)); }
  await b.close();
} else {
  const n = +flag || 6, probe = await open(page, 1920, 1080), T = await probe.run('duration'), caps = await probe.run('CAPS'); await probe.close();
  const total = Math.round(T * FPS), size = Math.ceil(total / n), parts = out + '.parts'; mkdirSync(parts, { recursive: true });
  await Promise.all(Array.from({ length: n }, async (_, k) => {
    const b = await open(page, 1920, 1080), f = spawn('ffmpeg', ['-y', '-loglevel', 'error', '-f', 'image2pipe', '-framerate', FPS, '-c:v', 'mjpeg', '-i', '-', '-threads', '2', '-c:v', 'libx264', '-preset', 'medium', '-crf', '17', '-vf', 'scale=in_range=full:out_range=tv:out_color_matrix=bt709,format=yuv420p', '-colorspace', 'bt709', '-color_primaries', 'bt709', '-color_trc', 'bt709', join(parts, `${k}.mp4`)], { stdio: ['pipe', 'inherit', 'inherit'] });
    const done = new Promise((ok, no) => f.on('exit', (c) => (c ? no(new Error('ffmpeg ' + c)) : ok())));
    for (let i = k * size; i < Math.min(total, (k + 1) * size); i++) { await b.run(`frame(${i / FPS})`); if (!f.stdin.write(await b.shot('jpeg', 95))) await new Promise((r) => f.stdin.once('drain', r)); }
    f.stdin.end(); await done; await b.close();
  }));
  writeFileSync(join(parts, 'list.txt'), Array.from({ length: n }, (_, k) => `file '${k}.mp4'`).join('\n'));
  await new Promise((ok, no) => spawn('ffmpeg', ['-y', '-loglevel', 'error', '-f', 'concat', '-i', join(parts, 'list.txt'), '-c', 'copy', '-movflags', '+faststart', out], { stdio: 'inherit' }).on('exit', (c) => (c ? no(new Error('concat')) : ok())));
  rmSync(parts, { recursive: true });
  const ts = (s) => new Date(Math.round(s * 1000)).toISOString().slice(11, 23).replace('.', ',');
  writeFileSync(out.replace(/\.mp4$/, '.en.srt'), caps.filter((c) => c[1]).map(([a, s], i) => `${i + 1}\n${ts(a)} --> ${ts((caps.find((c) => c[0] > a)?.[0] ?? T) - .05)}\n${s}\n`).join('\n'));
  console.log(out, T);
}

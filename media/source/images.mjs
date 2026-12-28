// node images.mjs OUT  renders every still.
import { writeFileSync, mkdirSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { join, dirname } from 'node:path';
import { open } from './browser.mjs';
const out = process.argv[2]; mkdirSync(out, { recursive: true });
const page = pathToFileURL(join(dirname(process.argv[1]), 'images.html')).href;
await Promise.all([['cover', 1280, 720, 1], ['social', 1280, 640, 1], ['architecture', 1920, 820, 1], ['fork', 1600, 700, 1], ['uncertain-create', 1600, 830, 1]].map(async ([n, w, h, k]) => {
  const b = await open(page + '#' + n, w, h, k); writeFileSync(join(out, n + '.png'), await b.shot()); await b.close(); console.log(n);
}));

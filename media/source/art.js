// Shared drawings. Orange is the source machine, teal the fork, everywhere.
const C = { ice: '#DDE9EE', pale: '#EEF5F7', ink: '#0B2230', dim: '#46606E', src: '#D14A00', fork: '#0A8296', srcT: '#FF9A5C', forkT: '#5FD3E0' };
const text = (x, y, s, size, o = {}) => `<text x="${x}" y="${y}" font-size="${size}" fill="${o.fill || C.ink}" font-weight="${o.w || 400}" text-anchor="${o.a || 'start'}" ${o.mono ? 'font-family="Cascadia Mono"' : ''}>${s}</text>`;
const lines = (x, y, a, size, lh, o) => a.map((s, i) => text(x, y + i * lh, s, size, o)).join('');
const arrow = (x1, y1, x2, y2, color = C.ink, w = 4) => {
  const a = Math.atan2(y2 - y1, x2 - x1), h = 16, p = (d) => `${x2 - h * Math.cos(a + d)},${y2 - h * Math.sin(a + d)}`;
  return `<path d="M${x1},${y1} L${x2 - 10 * Math.cos(a)},${y2 - 10 * Math.sin(a)}" stroke="${color}" stroke-width="${w}" fill="none"/><path d="M${x2},${y2} L${p(.45)} L${p(-.45)} Z" fill="${color}"/>`;
};
const box = (x, y, w, h, o = {}) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${o.r ?? 6}" fill="${o.fill || C.pale}" stroke="${o.stroke || C.ink}" stroke-width="${o.sw ?? 3}"/>`;

// One process, frozen in a Point, going on twice. w x h drawing area at x, y.
function lifeline(x, y, w, h, o = {}) {
  const px = x + w * (o.at ?? .42), mid = y + h * .5, up = y + h * .2, dn = y + h * .8, sw = o.sw || 26, c = h * .55;
  return `<path d="M${x},${mid} H${px} C${px + c},${mid} ${px + c * .6},${dn} ${px + c * 1.7},${dn} H${x + w}" stroke="${C.fork}" stroke-width="${sw}" fill="none"/>
  <path d="M${x},${mid} H${px} C${px + c},${mid} ${px + c * .6},${up} ${px + c * 1.7},${up} H${x + w}" stroke="${C.src}" stroke-width="${sw}" fill="none"/>
  <circle cx="${px}" cy="${mid}" r="${sw * 1.35}" fill="${C.pale}" stroke="${C.ink}" stroke-width="${sw * .36}"/>`;
}

// 1760 x 700
function architecture(step = 9) {
  const on = (n, s) => `<g opacity="${step >= n ? 1 : Math.max(0, step - n + 1)}">${s}</g>`;
  return on(0, box(0, 60, 300, 150) + text(24, 112, 'main.tf', 34, { w: 700 }) + lines(24, 152, ['machines, disks,', 'networks, Points'], 26, 32, { fill: C.dim }))
  + on(1, arrow(150, 210, 150, 290) + box(0, 290, 300, 120) + lines(24, 340, ['OpenTofu', 'or Terraform'], 34, 42, { w: 700 }))
  + on(2, arrow(300, 350, 400, 350) + text(350, 330, 'v6', 26, { a: 'middle', fill: C.dim })
    + `<rect x="400" y="60" width="520" height="580" rx="6" fill="${C.ink}"/>` + text(432, 118, 'Virtax Declarative', 40, { w: 700, fill: '#fff' })
    + lines(432, 160, ['Go provider, generated gRPC clients'], 26, 32, { fill: '#B9CFD9' })
    + [['Marks what it owns', 'three labels on every object'], ['Refuses unsafe plans', 'before anything changes'], ['Never repeats an uncertain create', 'finds it again by its labels'], ['Asks the server, not the state', 'and never guesses that it is gone']]
      .map(([a, b], i) => `<rect x="432" y="${206 + i * 106}" width="6" height="74" fill="${C.srcT}"/>` + text(456, 236 + i * 106, a, 28, { w: 600, fill: '#fff' }) + text(456, 270 + i * 106, b, 26, { fill: '#B9CFD9' })).join(''))
  + on(3, arrow(920, 350, 1060, 350) + text(990, 330, 'gRPC', 26, { a: 'middle', fill: C.dim })
    + box(1060, 0, 700, 700, { fill: 'none' }) + text(1092, 52, 'Virtax cluster', 36, { w: 700 }) + text(1728, 52, 'control API :7400', 26, { a: 'end', fill: C.dim })
    + box(1092, 84, 636, 584, { fill: C.pale, sw: 0 }) + text(1116, 122, 'both machines on one private network', 26, { fill: C.dim })
    + `<rect x="1116" y="150" width="588" height="112" rx="6" fill="${C.src}"/>` + text(1140, 196, 'Source machine', 34, { w: 700, fill: '#fff' }) + text(1140, 236, 'Redis runs on its own disk', 27, { fill: '#fff' }))
  + on(4, arrow(1410, 262, 1410, 326) + text(1430, 304, 'capture while it runs', 26, { fill: C.dim })
    + box(1116, 326, 588, 112) + text(1140, 372, 'Point', 34, { w: 700 }) + text(1140, 412, 'memory, processes and a frozen disk', 27, { fill: C.dim }))
  + on(5, arrow(1410, 438, 1410, 520) + text(1430, 488, 'copy disk, resume', 26, { fill: C.dim })
    + `<rect x="1116" y="520" width="588" height="124" rx="6" fill="${C.fork}"/>` + text(1140, 570, 'Fork machine', 34, { w: 700, fill: '#fff' }) + text(1140, 612, 'same process, own disk, address and ID', 27, { fill: '#fff' }));
}

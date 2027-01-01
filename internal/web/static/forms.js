// The settings as form fields.
import { badge, el, load, notice } from './parts.js';

const text = (v) => (Array.isArray(v) ? v.join('\n') : v && typeof v === 'object' ? labelLines(v) : v == null ? '' : String(v));
const labelLines = (v) => Object.entries(v).map(([long, short]) => `${long} = ${short}`).join('\n');
const yesNo = (v) => (v ? 'Yes' : 'No');
const same = (a, b) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

// worded is a value in a sentence.
export const worded = (v) => (typeof v === 'boolean' ? yesNo(v) : text(v).replaceAll('\n', ', '));

// words are a setting's name and explanation here. Without a help of its own a
// setting has the one that the command line shows. short is a narrow field, and
// empty stands in one that has no value.
const words = {
  name: { label: 'Name', help: 'Up to 32 letters, digits, - or _.' },
  lines: { label: 'Lines', help: 'None picked means all of them.' },
  min_lead: { label: 'Walk to the stop', help: 'Hides departures sooner than this, such as 5m.', short: true },
  per_row: { label: 'Times in a row', help: 'How many departures to show for each line.', short: true },
  headsigns: { label: 'Destinations', help: 'Only departures whose destination contains one of these. One on each line.' },
  directions: { label: 'Directions', help: 'Only these, as the agency names them, such as Westbound. One on each line.' },
  keep_canceled: { label: 'Show canceled trips', help: 'Struck through.' },
  window: { label: 'How far ahead to look', help: 'Such as 90m or 2h.', short: true },
  'clock.show': { label: 'Show on the clock', help: 'Otherwise only these pages and the terminal have it.' },
  'clock.active_hours': { label: 'Hours on the clock', help: 'Such as 06:30-23:30.', empty: 'All day' },
  'clock.layout': { label: 'Layout on the clock', help: '' },
  'clock.group': { label: 'One row for each', choices: { destination: 'Destination', direction: 'Direction', train: 'Train' }, help: 'Direction does not go with the Grid layout, and Train goes only with Rows.' },
  'clock.max_rows': { label: 'Rows at most', help: 'In the rows layout.', short: true },
  'clock.labels': { label: 'Shorter names', help: 'One on each line, as Long name = Short name.' },
  'clock.overflow': { label: 'Names that do not fit', choices: { scroll: 'Scroll', clip: 'Cut off' }, help: '' },
  'clock.next_text': { label: 'Text before the next departure', help: 'When there is none in the time that the board looks ahead.' },
  'clock.empty_text': { label: 'Text without departures', help: '' },
  'clock.font': { label: 'Font of lines and minutes', help: 'As the clock names it.' },
  'clock.name_font': { label: 'Font of destinations', help: 'As the clock names it. Empty picks one that draws the accents well.' },
  'clock.duration': { label: 'Time on the display', help: 'In each rotation, such as 10s. Empty means the clock\u2019s own setting.', short: true },
  'clock.poll_interval': { label: 'How often to fetch', help: 'At least 15s.', short: true },
  'clock.max_stale': { label: 'How long to keep old times', help: 'While the agency does not answer.', short: true },
  'clock.lifetime': { label: 'How long the clock waits for news', help: 'Then it drops the board. Empty means three times as long as between fetches.', short: true },
  'clock.url': { label: 'Address', help: 'Such as 192.0.2.7. Empty means that there is no clock.' },
  'clock.quiet_hours': { label: 'Quiet hours', help: 'When to hide every board and make no requests, such as 23:30-06:30.' },
  'clock.timezone': { label: 'Time zone', help: 'Such as Europe/Lisbon. Empty means that of the server.' },
  'board clock.timezone': { label: 'Time zone', help: 'For this board\u2019s hours. Empty means the one of the clock.' },
  long_waits: { label: 'Waits of an hour or more', choices: { time: 'As a time, 17:42', minutes: 'In minutes, 95' }, help: '' },
  show_timezone: { label: 'Always name the time zone', help: 'Otherwise only when it differs from the server\u2019s.' },
};

const wordsFor = (s) => words[`${s.scope} ${s.key}`] ?? words[s.key] ?? { label: s.key };

const input = (props) => Object.assign(el('input'), { autocomplete: 'off', spellcheck: false }, props);

// Each kind of field has nodes, get, which gives the value as JSON or null for
// none, and set. single is false for a group of inputs.

function textField(s, w) {
  const long = s.kind === 'list' || s.kind === 'labels';
  const node = long ? Object.assign(el('textarea'), { rows: 2, spellcheck: false }) : input({ type: 'text', placeholder: w.empty ?? text(s.default) });
  if (w.short) node.className = 'short';
  const lines = () => node.value.split('\n').map((l) => l.trim()).filter(Boolean);
  const get = {
    number: () => (/^\d+$/.test(node.value.trim()) ? Number(node.value) : node.value.trim() || null),
    list: () => (lines().length ? lines() : null),
    labels: () => {
      const pairs = lines().map((l) => [l.slice(0, l.lastIndexOf('=')).trim(), l.slice(l.lastIndexOf('=') + 1).trim()]);
      if (!pairs.length) return null;
      // As it is, for the server to refuse.
      return pairs.every(([long, short]) => long && short) ? Object.fromEntries(pairs) : node.value;
    },
  }[s.kind];
  return { single: true, nodes: [node], input: node, get: get ?? (() => node.value.trim() || null), set: (v) => (node.value = text(v)) };
}

function yesNoField(s) {
  const node = input({ type: 'checkbox', className: 'check' });
  return { single: true, nodes: [node], input: node, get: () => node.checked, set: (v) => (node.checked = v ?? s.default ?? false) };
}

function choiceField(s, w, id) {
  const labels = s.choices.map((c) => {
    const radio = input({ type: 'radio', name: id, value: c });
    if (s.key !== 'clock.layout') return el('label', '', radio, w.choices?.[c] ?? c);
    const [name, about] = layouts[c] ?? [c, ''];
    return el('label', '', radio, sketch(c), el('b', '', name), el('span', '', about));
  });
  const box = el('div', s.key === 'clock.layout' ? 'layouts' : 'choice', ...labels);
  const radios = labels.map((l) => l.querySelector('input'));
  return {
    nodes: [box],
    input: radios[0],
    get: () => {
      const picked = radios.find((r) => r.checked)?.value ?? null;
      return picked === s.default ? null : picked;
    },
    set: (v) => radios.forEach((r) => (r.checked = r.value === (v ?? s.default))),
  };
}

// linesField has a tag for each line that is set or, by offer, known to leave
// from the stop, and a field for others.
function linesField() {
  const other = input({ type: 'text', className: 'other', placeholder: 'Another line' });
  other.setAttribute('aria-label', 'Another line');
  const box = el('div', 'picks', other);
  const tags = new Map();
  const tag = (line, on) => {
    let t = tags.get(line.name);
    if (!t) {
      t = { box: input({ type: 'checkbox' }), label: el('label') };
      t.label.append(t.box, badge(line));
      tags.set(line.name, t);
      other.before(t.label);
    } else if (line.color) t.label.lastChild.replaceWith(badge(line));
    if (on !== undefined) t.box.checked = on;
  };
  return {
    nodes: [box],
    input: other,
    get: () => {
      const names = [...tags].filter(([, t]) => t.box.checked).map(([name]) => name);
      for (const n of other.value.split(',').map((n) => n.trim())) if (n && !names.includes(n)) names.push(n);
      return names.length ? names : null;
    },
    set: (v) => {
      other.value = '';
      for (const t of tags.values()) t.box.checked = false;
      for (const name of v ?? []) tag({ name }, true);
    },
    offer: (lines) => lines.forEach((l) => tag(l)),
  };
}

// field shows a setting s with its value. at is its place in an error's field,
// such as stops.1.lines. without a reason in locked it can be changed.
export function field(s, value, { at = s.key, locked } = {}) {
  const w = wordsFor(s);
  const id = `f-${at}`;
  const help = locked && locked !== true ? locked : w.help ?? s.help;
  const about = help ? [Object.assign(el('p', 'help', help), { id: `${id}-help` })] : [];
  if (locked) {
    const shown = typeof value === 'boolean' ? yesNo(value) : text(value);
    const out = el('output', '', shown || (s.kind === 'yes/no' ? yesNo(s.default) : w.empty ?? (text(s.default) || 'Not set')));
    return { at, key: s.key, node: el('div', 'field locked', el('div', '', el('span', 'label', w.label), ...about), out), changed: () => false };
  }
  const f = s.key === 'lines' ? linesField() : s.kind === 'yes/no' ? yesNoField(s) : s.choices ? choiceField(s, w, id) : textField(s, w);
  const error = Object.assign(el('p', 'error'), { id: `${id}-error`, hidden: true });
  let node;
  if (f.single) {
    f.input.id = id;
    const label = el('label', '', w.label);
    label.htmlFor = id;
    node = el('div', 'field', el('div', '', label, ...about), el('div', '', ...f.nodes, error));
  } else {
    node = el('fieldset', 'field', el('legend', 'label', w.label), ...about, el('div', '', ...f.nodes, error));
  }
  if (help) (f.single ? f.input : node).setAttribute('aria-describedby', `${id}-help`);
  f.set(value);
  const first = f.get();
  const other = Object.assign(el('p', 'help other-value'), { hidden: true });
  error.before(other);
  const fail = (message) => {
    node.classList.toggle('bad', !!message);
    error.hidden = !message;
    error.textContent = message;
    if (message) {
      f.input.setAttribute('aria-invalid', 'true');
      f.input.setAttribute('aria-describedby', error.id);
      const more = node.closest('details');
      if (more) more.open = true;
      f.input.focus();
    } else if (f.input.hasAttribute('aria-invalid')) {
      f.input.removeAttribute('aria-invalid');
      f.input.removeAttribute('aria-describedby');
      if (help && f.single) f.input.setAttribute('aria-describedby', `${id}-help`);
    }
  };
  node.addEventListener('input', () => fail(''));
  // meanwhile says what someone else saved for a field that was edited too.
  const meanwhile = (was) => {
    other.hidden = same(was, first);
    const shown = worded(first) || text(s.default) || 'empty';
    other.textContent = `Now ${shown} in the file. Saving puts yours in its place.`;
  };
  return { at, key: s.key, label: w.label, node, first, meanwhile, get: f.get, set: f.set, offer: f.offer, fail, changed: () => !same(f.get(), first) };
}

// more is fields that are seldom needed.
export const more = (title, fields) => (fields.length ? [el('details', '', el('summary', '', title), ...fields.map((f) => f.node))] : []);

// offerLines adds the lines that leave from a stop to the field of its lines.
export async function offerLines(f, system, stop) {
  if (!f?.offer) return;
  try {
    const r = await load(`/systems/${encodeURIComponent(system)}/departures?${new URLSearchParams({ stop })}`, AbortSignal.timeout(60_000));
    f.offer(r.boards.flatMap((b) => b.rows.map((row) => row.line)));
  } catch {
    // Lines can still be typed.
  }
}

const layouts = {
  departure: ['Departure', 'One line and direction, like a platform sign'],
  rows: ['Rows', 'Two lines or directions'],
  grid: ['Grid', 'Up to four lines, without destinations'],
};

const letters = { S: '34216', O: '75557', U: '55557', T: '72222', H: '55755', F: '74644', L: '44447', A: '25755', B: '65656', N: '65555', E: '74647', W: '55575', R: '65655', Y: '55222', 1: '26227', 2: '61247', 3: '61216', 5: '74616', 7: '71222', 8: '75757', 9: '75716' };

// sketch draws what a layout looks like on the clock's 52 by 16 pixels.
function sketch(layout) {
  const [red, purple, white, dim] = ['#ee352e', '#b933ad', '#f3efe6', '#9b958a'];
  // In the order that they are painted.
  const paths = { [red]: '', [purple]: '', [dim]: '', [white]: '' };
  const dots = (color, x, y, w = 1, h = 1) => {
    for (let i = x; i < x + w; i++) for (let j = y; j < y + h; j++) paths[color] += `M${i} ${j}h.88v.88h-.88z`;
  };
  const write = (words, x, y, color) => {
    for (const ch of words) {
      [...(letters[ch] ?? '')].forEach((bits, j) => [4, 2, 1].forEach((bit, i) => bits & bit && dots(color, x + i, y + j)));
      x += ch === ' ' ? 2 : 4;
    }
  };
  if (layout === 'departure') {
    write('SOUTH FERRY', 1, 1, white);
    dots(red, 0, 7, 52);
    dots(red, 0, 9, 2, 6);
    [['3', 5], ['9', 14], ['15', 23]].forEach(([n, x]) => write(n, x, 9, white));
    dots(dim, 11, 11);
    dots(dim, 20, 11);
  } else if (layout === 'rows') {
    [['S FERRY', '3', 1], ['FLATBUSH', '5', 9]].forEach(([name, n, y]) => {
      dots(red, 0, y, 1, 6);
      write(name, 3, y, white);
      write(n, 48, y, white);
    });
  } else {
    [['1', '3', 0, 1], ['2', '5', 27, 1], ['3', '8', 0, 9], ['7', '12', 27, 9]].forEach(([line, n, x, y]) => {
      dots(line === '7' ? purple : red, x, y - 1, 7, 7);
      write(line, x + 2, y, white);
      write(n, x + 24 - n.length * 4, y, white);
    });
  }
  const make = (tag, attributes, ...kids) => {
    const e = document.createElementNS('http://www.w3.org/2000/svg', tag);
    for (const [k, v] of Object.entries(attributes)) e.setAttribute(k, v);
    e.append(...kids);
    return e;
  };
  return make('svg', { viewBox: '-1 -1 54 18', 'aria-hidden': 'true' }, make('path', { d: 'M-1-1h54v18h-54z', fill: '#0d0c0a' }), ...Object.entries(paths).map(([fill, d]) => make('path', { d, fill })));
}

// place shows an error where it belongs: at its field, or in box.
export function place(e, fields, box) {
  const f = fields.find((f) => f.at === e.field && f.fail);
  if (f) f.fail(e.message);
  else {
    box.replaceChildren(notice(e.message));
    box.scrollIntoView({ block: 'nearest' });
  }
}

export const unreachable = 'Can\u2019t reach Urbanist Timetable, so this may not be saved. What you typed is still here.';

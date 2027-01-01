import { $, aftermath, arrive, block, button, crumbs, el, flash, hosted, leave, link, load, notice, numeral, obtained, outside, Refusal, send, show, unanswered } from './parts.js';
import { field, guide, leaving, more, place, unreachable, worded } from './forms.js';

const root = $('settings');
let name = new URLSearchParams(location.search).get('board');
let config;
let fields = [];
let saving = false;

const boardAt = (n) => `/settings?${new URLSearchParams({ board: n })}`;
const changed = () => fields.filter((f) => f.changed());
const problem = el('div');

function count(text) {
  const n = changed().length;
  $('savebar').hidden = !n && !text;
  $('discard').hidden = $('save').hidden = !n;
  $('discard').disabled = $('save').disabled = saving;
  $('count').textContent = text ?? `${n} ${n === 1 ? 'change' : 'changes'} not saved`;
}

const nodes = (list) => list.map((f) => f.node);

// part is a section under a rule, numbered when it is one of several.
const part = (number, title, ...kids) => el('section', 'part', el('div', 'break', ...(number ? [numeral(number)] : []), el('h2', 'title', title)), ...kids);

const addStop = () => Object.assign(link('/find', 'Find a stop to add'), { className: 'more-link' });

function say(r, text) {
  const notes = aftermath(r);
  $('flash').replaceChildren(...(notes.length ? [notice(text, '', ...notes.map((n) => el('p', '', n)))] : []));
}

function boardList(boards) {
  if (!boards.length) return el('p', 'after', 'There are none yet. ', addStop());
  const ul = el('ul', 'index');
  ul.setAttribute('role', 'list');
  for (const b of boards) {
    const a = link(boardAt(b.name), '');
    const where = el('em', '', whereOf(b));
    where.dataset.board = b.name;
    a.append(el('strong', '', b.name), where, el('span', 'side on', config.writable ? 'Change' : 'Show'));
    ul.append(el('li', '', a));
  }
  return el('div', '', ul, el('p', 'after', addStop()));
}

function whereOf(b, title) {
  const systems = [...new Set(b.stops.map((s) => s.system_title))];
  return `${title ?? b.stops.map((s) => s.stop).join(' and ')}, ${systems.join(' and ')}`;
}

// titles puts the stops' names where there are only IDs, once they are known. A
// slow board is asked for again.
async function titles(boards, tries = 10) {
  try {
    const query = name ? `?${new URLSearchParams({ board: name })}` : '';
    const r = await load(`/departures${query}`, AbortSignal.timeout(20_000));
    for (const b of boards) {
      const title = r.boards.find((o) => o.name === b.name)?.title;
      for (const e of document.querySelectorAll('[data-board]')) if (title && e.dataset.board === b.name) e.textContent = whereOf(b, title);
    }
    if (r.boards.some((b) => b.loading) && tries > 1) setTimeout(titles, 3000, boards, tries - 1);
  } catch {
    // The IDs stay.
  }
}

const count1000 = (n) => n.toLocaleString('en-US');

// origins lists the systems that the boards read and how, with the requests that
// the clock makes where they are limited.
async function origins(box) {
  const [known, status] = await Promise.allSettled([load('/departures', AbortSignal.timeout(20_000)), load('/status', AbortSignal.timeout(20_000))]);
  const systems = new Map((known.value?.boards ?? []).flatMap((b) => b.sources ?? []).map((s) => [s.system, s]));
  if (!systems.size) {
    box.replaceChildren(el('p', '', known.value ? 'Nothing yet: add a board first.' : 'Can\u2019t tell right now.'));
    return;
  }
  const list = el('dl', 'from');
  for (const s of systems.values()) list.append(el('div', '', el('dt', '', s.title), el('dd', '', `${obtained(s.via)}.`)));
  for (const k of status.value?.keys ?? []) {
    const how = k.set ? ['Set.'] : ['Not set. Add it where Urbanist Timetable runs, and restart. ', outside(k.url, 'Get a key')];
    list.append(el('div', '', el('dt', 'var', k.name), el('dd', '', ...how)));
  }
  for (const q of status.value?.quota ?? []) {
    const bar = el('i');
    bar.style.width = `${Math.min(100, (100 * q.requests_per_month) / q.quota)}%`;
    const advice = q.over ? ' That is too many: show those boards for fewer hours, or raise refresh_interval in the file.' : '';
    const text = `About ${count1000(q.requests_per_month)} of ${count1000(q.quota)} a month, for the clock. Open pages can add to them.${advice}`;
    list.append(el('div', '', el('dt', '', 'Requests to Transitland'), el('dd', '', el('div', 'gauge', bar), text)));
  }
  box.replaceChildren(list);
}

const states = { running: 'Running.', failing: 'Not reached.', off: 'Off.', 'not started': 'Not started.', kept: 'It goes on with the settings it had.' };

async function clockState(p) {
  try {
    const { clock } = await load('/status', AbortSignal.timeout(20_000));
    const more = clock.error ?? (clock.state === 'running' && !clock.sent ? 'Nothing has been sent to it yet.' : '');
    show(p, [el('b', '', states[clock.state] ?? clock.state), el('span', '', ` ${more}`)]);
  } catch {
    show(p, [el('span', '', 'Can\u2019t tell how it is doing right now. Trying again.')]);
  }
  // A clock that is off takes a while to show that.
  setTimeout(() => p.isConnected && clockState(p), 5000);
}

// general and boardForm give the sections of a form, and the blocks beside it.
function general() {
  const settings = config.settings.filter((s) => s.scope === 'file');
  const make = (s) => field(s, config.values[s.key], { locked: s.locked || !config.writable });
  const clock = settings.filter((s) => s.key.startsWith('clock.') && (config.clock || s.key === 'clock.url')).map(make);
  const rest = settings.filter((s) => !s.key.startsWith('clock.')).map(make);
  fields = [...clock, ...rest];
  titles(config.boards);
  const from = el('div', '', el('p', '', 'Asking\u2026'));
  origins(from);
  if (hosted) {
    const account = block('Your account', el('p', '', 'Your devices, a link for another one, and a copy of your boards.'), el('p', '', link('/account', 'Open your account')));
    account.classList.add('amber');
    return { parts: [part(1, 'Boards', boardList(config.boards)), part(2, 'These pages', ...nodes(rest))], beside: [account, block('Sources', from)] };
  }
  const state = el('p', '', config.clock ? 'Asking how it is doing\u2026' : 'Boards can also show on an Ulanzi TC002 with AWTRIX NG. Give its address if you have one.');
  if (config.clock) clockState(state);
  const file = block('The file', el('p', '', 'All of this is kept in config.toml, which you can also edit by hand.'));
  file.classList.add('amber');
  return {
    parts: [part(1, 'Boards', boardList(config.boards)), part(2, 'The clock', ...nodes(clock)), part(3, 'These pages and the terminal', ...nodes(rest))],
    beside: [block('The clock', state), block('Sources', from), file],
  };
}

// stopID tells a board's stops apart, also when one is listed twice.
function stopID(stops, i) {
  const same = (s) => s.system === stops[i].system && s.stop === stops[i].stop;
  return JSON.stringify([stops[i].system, stops[i].stop, stops.slice(0, i).filter(same).length]);
}

// timing is the clock's settings that are seldom needed, apart from those about
// how a board looks.
const timing = ['clock.timezone', 'clock.show_for', 'clock.poll_interval', 'clock.keep_old_for', 'clock.remove_after'];

const first = ['lines', 'destinations', 'walk_time', 'per_row', 'clock.show', 'clock.active_hours', 'clock.layout'];

function boardForm(b) {
  const locked = !config.writable || !b.editable;
  const make = (scope, values, at, stop = '') =>
    config.settings
      .filter((s) => s.scope === scope && (config.clock || !s.clock_only))
      .map((s) => Object.assign(field(s, values[s.key], { at: at + s.key, locked }), { stop }));
  const usual = (list) => first.map((key) => list.find((f) => f.key === key)).filter(Boolean);
  const rest = (list, clock) => list.filter((f) => !first.includes(f.key) && f.key.startsWith('clock.') === clock);
  const forClock = (list) => {
    const [looks, times] = [false, true].map((timed) => rest(list, true).filter((f) => timing.includes(f.key) === timed));
    return [...more('Rows, names and fonts on the clock', looks), ...more('Timing on the clock', times)];
  };
  const called = field({ key: 'name', scope: 'board', kind: 'text' }, b.name, { locked });
  const of = make('board', b.values, '');
  const listed = b.stops[0].values !== undefined;
  const parts = [];
  const stops = [];
  if (listed) {
    fields = [called, ...of];
    parts.push(el('section', 'part', called.node, ...nodes(usual(of)), ...more('More for this board', rest(of, false)), ...forClock(of)));
    b.stops.forEach((s, i) => {
      const its = make('stop', s.values, `stops.${i}.`, stopID(b.stops, i));
      fields.push(...its);
      stops.push({ fields: its, rows: [], at: s });
      parts.push(part(i + 1, `Stop ${s.stop}, ${s.system_title}`, ...nodes(usual(its)), ...more('More for this stop', rest(its, false))));
    });
  } else {
    const all = [...make('stop', b.values, '', stopID(b.stops, 0)), ...of];
    fields = [called, ...all];
    stops.push({ fields: all, rows: [], at: b.stops[0] });
    parts.push(el('section', 'part', called.node, ...nodes(usual(all)), ...more('More for this stop', rest(all, false)), ...forClock(all)));
  }
  const update = guide(fields, stops);
  if (!locked) {
    for (const s of stops) {
      leaving(s.at.system, s.at.stop).then((rows) => {
        s.rows = rows;
        update();
      });
    }
  }
  const where = el('span', '', whereOf(b));
  where.dataset.board = b.name;
  titles([b]);
  const other = el('p', '', 'For another stop, ', link('/find', 'add a new board'), ' and remove this one.');
  return { parts, update, beside: [block('The stop', el('p', '', where), other)] };
}

function removal(b) {
  const box = el('div');
  const ask = el('button', '', `Remove ${b.name}`);
  ask.type = 'button';
  const idle = () => {
    box.replaceChildren(el('p', '', config.clock ? 'It leaves these pages and the clock.' : 'It leaves these pages.'), ask);
  };
  ask.addEventListener('click', () => {
    const yes = Object.assign(el('button', 'primary', 'Remove it'), { type: 'button' });
    const no = Object.assign(el('button', '', 'Keep it'), { type: 'button' });
    const text = el('p', '', el('b', '', `Remove ${b.name}?`), hosted ? ' Its settings go too.' : ' Its settings and the comments beside it in config.toml go too.');
    const also = Object.assign(el('input'), { type: 'checkbox' });
    const sections = b.sections?.length ? [el('label', 'also', also, `Also remove [providers.${b.sections.join('] and [providers.')}], which only this board uses`)] : [];
    no.addEventListener('click', () => {
      idle();
      ask.focus();
    });
    yes.addEventListener('click', async () => {
      yes.disabled = no.disabled = true;
      try {
        await send('DELETE', `/boards/${encodeURIComponent(b.name)}${also.checked ? '?sections=true' : ''}`, config.version);
        fields = [];
        leave({ text: `Removed ${b.name}.`, notes: [] }, '/settings');
      } catch (e) {
        yes.disabled = no.disabled = false;
        refused(e);
      }
    });
    box.replaceChildren(text, ...sections, el('div', 'actions', yes, no));
    no.focus();
  });
  idle();
  const out = part(0, 'Remove this board', box);
  out.classList.add('danger');
  return out;
}

function draw() {
  const b = config.boards.find((b) => b.name === name);
  problem.replaceChildren();
  const form = Object.assign(el('form', 'form'), { id: 'form', noValidate: true });
  form.addEventListener('input', () => {
    made.update?.();
    count();
  });
  form.addEventListener('submit', save);
  const page = [];
  let made = { parts: [], beside: [] };
  if (name === null) {
    crumbs(el('b', '', 'Settings'));
    page.push(el('div', 'head', el('h1', '', 'Settings'), el('p', 'deck', hosted ? 'Your boards, your account, and how the times are written.' : 'Your boards, the clock, and how the times are written.')));
    made = general();
  } else {
    crumbs(link('/settings', 'Settings'), el('b', '', name));
    page.push(el('div', 'head', el('h1', '', name)));
    if (b) made = boardForm(b);
    else fields = [];
    if (!b) problem.append(notice('There is no board with this name.'));
    else if (config.writable && !b.editable) problem.append(notice('This board can only be changed in the file.', 'It is written on one line. Write it under its own [[boards]], then it can be changed here.'));
  }
  if (!config.writable) problem.append(notice('These settings can only be read.', config.read_only));
  document.title = `${name ?? 'Settings'} \u2013 Urbanist Timetable`;
  form.append(...made.parts);
  const main = el('div', '', form, ...(b && config.writable ? [removal(b)] : []));
  root.replaceChildren(...page, problem, el('div', 'spread', main, el('aside', 'rail', ...made.beside)));
  count();
}

// again reads the configuration, and puts what was typed back into it.
async function again(saved) {
  let next;
  try {
    next = await load('/config', AbortSignal.timeout(20_000));
  } catch (e) {
    if (saved) problem.replaceChildren(notice('Saved, but the page could not be brought up to date.', 'Load it again before you change more.'));
    else refused(e);
    return false;
  }
  if (!saved && name !== null && !next.boards.some((b) => b.name === name)) {
    problem.replaceChildren(notice(`There is no board called ${name} any more.`, 'It was renamed or removed. What you typed is still here to look at, but cannot be saved.', el('div', 'actions', button('/settings', 'See all boards'))));
    return false;
  }
  const typed = saved ? [] : changed().map((f) => [f, f.get()]);
  config = next;
  draw();
  const lost = [];
  for (const [old, value] of typed) {
    // By the stop itself, since its place in the list can be another's now.
    const f = fields.find((f) => f.key === old.key && f.stop === old.stop && f.set);
    if (f) {
      f.set(value);
      f.meanwhile(old.first);
    } else lost.push(`${old.label}: ${worded(value) || 'empty'}`);
  }
  if (lost.length) problem.append(notice('Some of what you typed has no place any more.', 'Its stop or setting was removed, or can no longer be changed here.', ...lost.map((l) => el('p', '', l))));
  count();
  return true;
}

function refused(e) {
  if (e instanceof Refusal && e.status === 412) {
    const load = Object.assign(el('button', 'primary', 'Load the new values'), { type: 'button' });
    load.addEventListener('click', () => again(false));
    problem.replaceChildren(notice(`${hosted ? 'Your boards' : 'The configuration'} changed while you were editing, so nothing was saved.`, 'What you typed is still here. Load the new values around it, check them, then save again.', el('div', 'actions', load)));
    load.focus();
    return;
  }
  place(e instanceof Refusal ? e : { message: unreachable }, fields, problem);
}

async function save(event) {
  event.preventDefault();
  const edits = changed();
  if (!edits.length || saving) return;
  const body = { values: {} };
  for (const f of edits) {
    const [, stop, key] = /^stops\.(\d+)\.(.+)$/.exec(f.at) ?? [];
    if (key) ((body.stops ??= {})[stop] ??= {})[key] = f.get();
    else if (f.at === 'name') body.name = f.get() ?? '';
    else body.values[f.at] = f.get();
  }
  saving = true;
  // What is typed now would be lost with the new values.
  $('form').inert = true;
  count('Saving\u2026');
  problem.replaceChildren();
  let r;
  try {
    r = await send('PATCH', name === null ? '/settings' : `/boards/${encodeURIComponent(name)}`, config.version, body);
  } catch (e) {
    saving = false;
    $('form').inert = false;
    count();
    refused(e);
    return;
  }
  saving = false;
  if (name !== null && r.board !== name) {
    name = r.board;
    history.replaceState(null, '', boardAt(name));
  }
  for (const f of edits) f.changed = () => false;
  const fresh = await again(true);
  say(r, 'Saved, with something left to do.');
  if (!fresh) return;
  count('Saved.');
  setTimeout(() => $('count').textContent === 'Saved.' && count(), 3000);
}

$('discard').addEventListener('click', () => draw());
addEventListener('beforeunload', (e) => changed().length && e.preventDefault());
addEventListener('signed-out', (e) => changed().length && e.preventDefault());

const said = arrive();
if (said) flash(said);
try {
  config = await load('/config', AbortSignal.timeout(20_000));
} catch (e) {
  root.replaceChildren(el('div', 'head', el('h1', '', 'Settings')), notice(e instanceof Refusal ? e.message : unanswered('load this page again')));
}
if (config) draw();

import { $, aftermath, arrive, el, leave, link, load, notice, Refusal, send, show } from './parts.js';
import { field, more, offerLines, place, unreachable, worded } from './forms.js';

const root = $('settings');
let name = new URLSearchParams(location.search).get('board');
let config;
let fields = [];
let saving = false;

const boardAt = (n) => `/settings?${new URLSearchParams({ board: n })}`;
const changed = () => fields.filter((f) => f.changed());
const problem = el('div', 'part');

function count(text) {
  const n = changed().length;
  $('savebar').hidden = !n && !text;
  $('discard').hidden = $('save').hidden = !n;
  $('discard').disabled = $('save').disabled = saving;
  $('count').textContent = text ?? `${n} ${n === 1 ? 'change' : 'changes'} not saved`;
}

const nodes = (list) => list.map((f) => f.node);

function say(r, text) {
  const notes = aftermath(r);
  $('flash').replaceChildren(...(notes.length ? [notice(text, '', ...notes.map((n) => el('p', '', n)))] : []));
}

function boardList(boards) {
  if (!boards.length) return el('p', 'after', 'There are none yet. ', link('/find', 'Find a stop to add'));
  const ul = el('ul', 'list');
  ul.setAttribute('role', 'list');
  for (const b of boards) {
    const a = link(boardAt(b.name), '');
    const where = el('em', '', whereOf(b));
    where.dataset.board = b.name;
    a.append(el('strong', '', b.name), where, el('span', '', config.writable ? 'Change' : 'Show'));
    ul.append(el('li', '', a));
  }
  return el('div', '', ul, el('p', 'after', link('/find', 'Find a stop to add')));
}

function whereOf(b, title) {
  const systems = [...new Set(b.stops.map((s) => s.system_title))];
  return `${title ?? b.stops.map((s) => s.stop).join(' and ')}, ${systems.join(' and ')}`;
}

// titles puts the stops' names where there are only IDs, once they are known.
async function titles(boards) {
  try {
    const query = name ? `?${new URLSearchParams({ board: name })}` : '';
    const r = await load(`/departures${query}`, AbortSignal.timeout(20_000));
    for (const b of boards) {
      const title = r.boards.find((o) => o.name === b.name)?.title;
      for (const e of document.querySelectorAll('[data-board]')) if (title && e.dataset.board === b.name) e.textContent = whereOf(b, title);
    }
  } catch {
    // The IDs stay.
  }
}

const states = { running: 'Running.', failing: 'Not reached.', off: 'Off.', 'not started': 'Not started.', kept: 'It goes on with the settings it had.' };

async function clockState(p) {
  try {
    const { clock } = await load('/status', AbortSignal.timeout(20_000));
    const more = clock.error ?? (clock.state === 'running' && !clock.sent ? 'Nothing has been sent to it yet.' : '');
    show(p, [el('b', '', states[clock.state] ?? clock.state), el('span', '', ` ${more}`)]);
  } catch {
    show(p, []);
  }
  // A clock that is off takes a while to show that.
  setTimeout(() => p.isConnected && clockState(p), 5000);
}

function general() {
  const file = config.settings.filter((s) => s.scope === 'file');
  const make = (s) => field(s, config.values[s.key], { locked: s.locked || !config.writable });
  const clock = file.filter((s) => s.key.startsWith('clock.') && (config.clock || s.key === 'clock.url')).map(make);
  const rest = file.filter((s) => !s.key.startsWith('clock.')).map(make);
  fields = [...clock, ...rest];
  const state = el('p', 'state', config.clock ? 'Asking how it is doing\u2026' : 'Boards can also show on an Ulanzi TC002 with AWTRIX NG. Give its address if you have one.');
  if (config.clock) clockState(state);
  titles(config.boards);
  return [
    el('section', 'part', el('h2', '', 'Boards'), boardList(config.boards)),
    el('section', 'part', el('h2', '', 'The clock'), state, ...nodes(clock)),
    el('section', 'part', el('h2', '', 'These pages and the terminal'), ...nodes(rest)),
  ];
}

// stopID tells a board's stops apart, also when one is listed twice.
function stopID(stops, i) {
  const same = (s) => s.system === stops[i].system && s.stop === stops[i].stop;
  return JSON.stringify([stops[i].system, stops[i].stop, stops.slice(0, i).filter(same).length]);
}

const first = ['lines', 'min_lead', 'per_row', 'clock.show', 'clock.active_hours', 'clock.layout'];

function boardForm(b) {
  const locked = !config.writable || !b.editable;
  const make = (scope, values, at, stop = '') =>
    config.settings
      .filter((s) => s.scope === scope && (config.clock || !s.clock_only))
      .map((s) => Object.assign(field(s, values[s.key], { at: at + s.key, locked }), { stop }));
  const usual = (list) => first.map((key) => list.find((f) => f.key === key)).filter(Boolean);
  const rest = (list, clock) => list.filter((f) => !first.includes(f.key) && f.key.startsWith('clock.') === clock);
  const called = field({ key: 'name', scope: 'board', kind: 'text' }, b.name, { locked });
  const of = make('board', b.values, '');
  const listed = b.stops[0].values !== undefined;
  const parts = [];
  const offers = [];
  if (listed) {
    fields = [called, ...of];
    parts.push(el('section', 'part', called.node, ...nodes(usual(of)), ...more('More for this board', rest(of, false)), ...more('More for the clock', rest(of, true))));
    b.stops.forEach((s, i) => {
      const its = make('stop', s.values, `stops.${i}.`, stopID(b.stops, i));
      fields.push(...its);
      offers.push([its, s]);
      parts.push(el('section', 'part', el('h2', '', `Stop ${s.stop}, ${s.system_title}`), ...nodes(usual(its)), ...more('More for this stop', rest(its, false))));
    });
  } else {
    const all = [...make('stop', b.values, '', stopID(b.stops, 0)), ...of];
    fields = [called, ...all];
    offers.push([all, b.stops[0]]);
    parts.push(el('section', 'part', called.node, ...nodes(usual(all)), ...more('More for this stop', rest(all, false)), ...more('More for the clock', rest(all, true))));
  }
  if (!locked) for (const [list, s] of offers) offerLines(list.find((f) => f.key === 'lines'), s.system, s.stop);
  titles([b]);
  return parts;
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
    const text = el('p', '', el('b', '', `Remove ${b.name}?`), ' Its settings and the comments beside it in config.toml go too.');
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
  return el('section', 'part danger', el('h2', '', 'Remove this board'), box);
}

function draw() {
  const b = config.boards.find((b) => b.name === name);
  problem.replaceChildren();
  const form = Object.assign(el('form', 'form'), { id: 'form', noValidate: true });
  form.addEventListener('input', () => count());
  form.addEventListener('submit', save);
  const page = [];
  if (name === null) {
    page.push(el('div', 'find wide', el('h1', '', 'Settings')));
    form.append(...general());
  } else {
    const sub = b ? el('p', 'sub', el('span', '', whereOf(b)), '. For another stop, ', link('/find', 'add a new board'), ' and remove this one.') : '';
    if (b) sub.firstChild.dataset.board = b.name;
    page.push(el('div', 'find wide', el('p', 'back', link('/settings', 'All settings')), el('h1', '', name), sub));
    if (b) form.append(...boardForm(b));
    else fields = [];
    if (!b) problem.append(notice('There is no board with this name in the configuration.'));
    else if (config.writable && !b.editable) problem.append(notice('This board can only be changed in the file.', 'It is written on one line. Write it under its own [[boards]], then it can be changed here.'));
  }
  if (!config.writable) problem.append(notice('These settings can only be read.', config.read_only));
  document.title = `${name ?? 'Settings'} \u2013 Urbanist Timetable`;
  root.replaceChildren(...page, problem, form, ...(b && config.writable ? [removal(b)] : []));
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
    problem.replaceChildren(notice(`There is no board called ${name} any more.`, 'It was renamed or removed. What you typed is still here to look at, but cannot be saved.', el('div', 'actions', link('/settings', 'See all boards'))));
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
    problem.replaceChildren(notice('The configuration changed while you were editing, so nothing was saved.', 'What you typed is still here. Load the new values around it, check them, then save again.', el('div', 'actions', load)));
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

const said = arrive();
if (said) $('flash').append(notice(said.text, '', ...said.notes.map((n) => el('p', '', n))));
try {
  config = await load('/config', AbortSignal.timeout(20_000));
} catch (e) {
  root.replaceChildren(el('div', 'find wide', el('h1', '', 'Settings')), notice(e instanceof Refusal ? e.message : 'Can\u2019t reach Urbanist Timetable. Check that it is running, then load this page again.'));
}
if (config) draw();

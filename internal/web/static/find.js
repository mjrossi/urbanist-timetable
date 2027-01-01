import { $, aftermath, badge, block, crumbs, el, follow, hosted, keySteps, leave, link, load, notice, outside, Refusal, send, show, sources, unanswered } from './parts.js';
import { field as settingField, guide, place, slug, unreachable } from './forms.js';

const params = new URLSearchParams(location.search);
const system = params.get('system');
const stop = params.get('stop');
const root = $('find');

const address = (o) => `/find?${new URLSearchParams(o)}`;
const path = (id, rest = '') => `/systems/${encodeURIComponent(id)}${rest}`;

const start = () => link('/find', 'Find a stop');

function item(href, name, sub, ...side) {
  const a = link(href, '');
  a.append(el('strong', '', name), el('em', '', sub), ...side);
  return el('li', '', a);
}

function index(items) {
  const ul = el('ul', 'index', ...items);
  ul.setAttribute('role', 'list');
  return ul;
}

const message = (text) => [el('p', 'none', text)];
const failure = (e) => message(e instanceof Refusal ? e.message : unanswered('search again'));

// lookup is a card with a search that starts when typing stops. find returns
// what to show for it, and what to credit for that; a newer search cancels it.
function lookup({ id, label, eyebrow, title, hint, help, busy, find, more = [], credits }) {
  const input = el('input');
  Object.assign(input, { id, type: 'search', autocomplete: 'off', spellcheck: false, placeholder: hint, maxLength: 100, value: params.get('q') ?? '' });
  const l = el('label', '', label);
  l.className = 'sr';
  l.htmlFor = id;
  const results = el('div', 'results');
  let running;
  let timer;
  const search = async () => {
    clearTimeout(timer);
    running?.abort();
    const mine = (running = new AbortController());
    const q = input.value.trim();
    // Back returns to the search as it was.
    if (q) params.set('q', q);
    else params.delete('q');
    history.replaceState(null, '', params.size ? address(params) : '/find');
    const long = q.length >= 2;
    const slow = long && setTimeout(() => show(results, message(busy)), 300);
    let found = {};
    try {
      if (long) found = await find(q, mine.signal);
    } catch (e) {
      found = { shown: failure(e) };
    }
    clearTimeout(slow);
    if (mine.signal.aborted) return;
    show(results, found.shown ?? []);
    sources(found.credits ?? credits);
    const n = results.querySelectorAll('li').length;
    $('found').textContent = !long ? '' : n ? `${n} found` : results.textContent;
  };
  input.addEventListener('input', () => {
    clearTimeout(timer);
    timer = setTimeout(search, 500);
  });
  input.addEventListener('keydown', (e) => e.key === 'Enter' && search());
  const about = Object.assign(el('p', 'hint', help), { id: `${id}-help` });
  input.setAttribute('aria-describedby', about.id);
  root.append(el('div', 'lookup', el('div', 'label', `\u00a7 ${eyebrow}`), el('h1', '', title), l, input, about, ...more), results);
  input.focus();
  search();
}

function agencyItem(s) {
  const data = s.data === 'realtime' ? 'Live times' : 'Schedule only';
  const key = s.unset?.length ? ', needs a key' : '';
  return item(address({ system: s.id }), s.title, s.place || s.id, el('span', s.data === 'realtime' ? 'side on' : 'side', data + key));
}

const cities = ['Boston', 'Chicago', 'Helsinki', 'Lisbon', 'London'];

function agencies() {
  lookup({
    id: 'agency',
    label: 'Agency or city',
    eyebrow: 'Look it up in the Timetable',
    title: 'Find a stop by agency or city.',
    hint: hosted ? 'Boston \u00b7 MTA \u00b7 BART' : 'Boston \u00b7 MTA \u00b7 Lisbon',
    help: 'Type a city or an agency\u2019s name, then pick your stop.',
    more: hosted ? [] : [el('div', 'try', el('span', '', 'Try one'), ...cities.map((c) => link(address({ q: c }), c)))],
    busy: 'Searching\u2026',
    find: async (q, signal) => {
      const r = await load(`/agencies?${new URLSearchParams({ q })}`, signal);
      const out = [];
      if (r.systems.length) out.push(index(r.systems.map(agencyItem)));
      else out.push(...message(`No agency found for \u201c${q}\u201d. ${r.suggestion ? `Did you mean \u201c${r.suggestion}\u201d?` : 'Search for the city or the agency first. Its stops come next.'}`));
      if (r.more) out.push(...message(`${r.more} more. Add a word to narrow the search.`));
      for (const p of r.problems ?? []) out.push(...message(p));
      return { shown: out, credits: r.credits };
    },
  });
  verified();
}

// verified lists the systems that the project checks itself, beside the search.
async function verified() {
  const others = block('What else works', el('p', 'pull', 'Any agency that publishes a GTFS timetable, from the New York subway to Lisbon\u2019s Metro.'));
  others.classList.add('amber');
  let known;
  try {
    const { systems } = await load('/systems', AbortSignal.timeout(20_000));
    known = index(systems.map((s) => item(address({ system: s.id }), s.title, s.place || s.id)));
  } catch (e) {
    [known] = failure(e);
  }
  $('rail').append(...(hosted ? [block('What works here', known)] : [block('Checked by this project', known), others]));
}

// tags are the lines at a stop, and where they go.
function tags(lines) {
  return (lines ?? []).slice(0, 10).map((l) => badge(l));
}

function towards(lines) {
  const names = [...new Set((lines ?? []).flatMap((l) => l.headsigns ?? []))];
  if (!names.length) return '';
  return `to ${names.slice(0, 2).join(' or ')}${names.length > 2 ? ` or ${names.length - 2} more` : ''}`;
}

function stopItem(s) {
  const sub = [s.station ? 'whole station' : '', towards(s.lines), s.id].filter(Boolean).join(', ');
  return item(address({ system, stop: s.id }), s.name, sub, el('span', 'side', ...tags(s.lines)));
}

// keyOf is the key that s lacks, for keySteps, or null.
const keyOf = (s) => (s.unset?.length ? { unset: s.unset, url: s.key_info || s.info_url, schedule: s.schedule_without } : null);

async function describe() {
  try {
    return await load(path(system));
  } catch (e) {
    return { title: system, failed: e };
  }
}

async function stops() {
  // Opening a directory's system can take a while the first time.
  root.append(el('h1', 'sr', 'Find a stop'), ...message('Loading\u2026'));
  const s = await describe();
  root.replaceChildren();
  crumbs(start(), el('b', '', s.title));
  if (s.failed) {
    root.append(el('h1', 'sr', s.title), ...failure(s.failed));
    return;
  }
  $('rail').append(block('The agency', el('p', 'title', s.title), ...(s.place ? [el('p', '', s.place)] : []), ...(loaded[s.via] ? [el('p', '', loaded[s.via])] : []), el('p', '', link('/find', 'Choose another'))));
  const key = keyOf(s);
  if (!key && s.schedule_without) root.append(el('p', 'none', 'Live times are not available here yet, so you get the timetable.'));
  if (key?.schedule) root.append(el('p', 'none', 'Live times need a key. You can save a stop now, with its timetable, and add the key later. ', outside(key.url, 'Get a key')));
  else if (key) {
    // Its stops cannot be searched without the key either.
    root.append(el('h1', 'sr', s.title), el('div', 'notice', keySteps(key)));
    return;
  }
  lookup({
    id: 'stop',
    label: 'Stop',
    eyebrow: s.title,
    title: 'Which stop?',
    hint: 'Part of its name',
    help: 'The start of its name is enough. Its ID works too.',
    credits: s.credits,
    busy: 'Searching. The first search can take a few minutes, while the schedule downloads.',
    find: async (q, signal) => {
      const r = await load(path(system, `/stops?${new URLSearchParams({ q })}`), signal);
      if (!r.stops.length) return { shown: message(`No stop found for \u201c${q}\u201d. ${r.suggestion ? `Did you mean \u201c${r.suggestion}\u201d?` : 'Try fewer words, or only the start of one.'}`) };
      const out = [index(r.stops.map(stopItem))];
      if (r.more) out.push(...message(`${r.more} more. Add a word to narrow the search.`));
      const station = r.stops.find((s) => s.station);
      if (station && !r.stops.some((s) => !s.station)) out.push(...message(`For one direction, search for a station\u2019s ID, such as ${station.id}, and pick a platform.`));
      return { shown: out };
    },
  });
}

// loaded says how the stops to search are obtained, and what that costs.
const loaded = {
  schedule: 'Its stops come from a timetable file, downloaded for the first search.',
  feeds: 'Its stops come from a timetable file, downloaded for the first search.',
  service: 'Its stops come from the agency\u2019s own service.',
  transitland: 'Its stops come from Transitland. Each search counts against your monthly requests.',
};

// keepForm saves the stop as a board. With again, node says why that cannot be
// done now, and a later try may work.
async function keepForm(title, key) {
  let config;
  try {
    config = await load('/config', AbortSignal.timeout(20_000));
  } catch (e) {
    return { node: notice('This stop cannot be saved now.', e instanceof Refusal ? e.message : 'Can\u2019t reach Urbanist Timetable.'), again: true };
  }
  if (!config.writable) return { node: notice('This stop cannot be saved here.', config.read_only) };
  const setting = (scope, key) => config.settings.find((s) => s.scope === scope && s.key === key);
  const make = (scope, key) => settingField(setting(scope, key));
  const called = settingField({ key: 'name', scope: 'board', kind: 'text', default: slug(title.slice(0, 32)) });
  const lines = make('stop', 'lines');
  const destinations = make('stop', 'destinations');
  const shown = config.clock ? make('board', 'clock.show') : null;
  const layout = config.clock ? make('board', 'clock.layout') : null;
  const fields = [called, lines, destinations, shown, layout].filter(Boolean);
  const its = { fields: [lines, destinations], rows: [] };
  const guided = guide(fields, [its]);
  const onClock = () => shown?.get() ?? true;
  const update = () => {
    if (layout) layout.node.hidden = !onClock();
    guided();
  };
  const save = Object.assign(el('button', 'primary', 'Save board'), { type: 'submit' });
  const problem = el('div');
  problem.setAttribute('role', 'alert');
  const lead = config.clock ? 'Save it as a board on the Departures page and on the clock.' : 'Save it as a board on the Departures page.';
  const head = el('div', 'slip-head', el('span', 'label', '\u00a7 New board'), el('h2', '', 'Keep this stop'), el('span', 'label', 'For the front page'));
  const form = el('form', 'form slip', head, el('div', 'slip-body', el('p', 'lead', lead), problem, ...fields.map((f) => f.node), el('div', 'actions', save)));
  form.noValidate = true;
  form.addEventListener('input', update);
  let typed = false;
  form.addEventListener('input', () => (typed = true));
  addEventListener('signed-out', (e) => typed && e.preventDefault());
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    save.disabled = true;
    save.textContent = 'Saving\u2026';
    problem.replaceChildren();
    const body = { system, stop, name: called.get() ?? '', lines: lines.get() ?? [], destinations: destinations.get() ?? [], layout: (onClock() && layout?.get()) || '', on_clock: onClock() };
    try {
      // Adding a board leaves the rest as it is, so any version will do.
      const { version } = await load('/config', AbortSignal.timeout(20_000));
      const r = await send('POST', '/boards', version, body);
      const where = config.clock && body.on_clock ? ' The clock shows it within a few seconds.' : '';
      const shows = !key || key.schedule;
      leave({ text: `Saved ${r.board}.${shows ? where : ''}`, board: r.board, notes: key ? (r.notes ?? []) : aftermath(r), key }, '/');
    } catch (e) {
      save.disabled = false;
      save.textContent = 'Save board';
      const field = e.field === 'layout' ? 'clock.layout' : e.field;
      place(e instanceof Refusal ? { message: e.status === 412 ? 'Your boards changed at the same moment. Save again.' : e.message, field, status: e.status } : { message: unreachable }, fields, problem);
    }
  });
  const offer = (rows) => {
    its.rows = rows;
    update();
  };
  return { node: form, offer };
}

async function departures() {
  const where = (title) => crumbs(start(), link(address({ system }), title), el('b', '', 'Departures'));
  where(system);
  root.append(el('h1', 'sr', 'Departures from this stop'));
  const described = describe();
  const another = el('p', '', link(address({ system }), 'Choose another stop'));
  const about = block('Is this the one?', another);
  let form;
  let tried;
  let making = false;
  // keep makes the form once, from the first answer b that allows it.
  const keep = async (b) => {
    if (form || making || b === tried || b.loading) return;
    tried = b;
    making = true;
    const s = await described;
    // An unknown stop is not worth keeping; one that lacks a key is.
    if (!b.error || s.unset?.length) {
      const made = await keepForm(b.title, keyOf(s));
      show($('keep'), [made.node]);
      if (!made.again) form = made;
      if (form?.offer) another.before(el('p', '', 'These are its departures now. If they look right, ', link('#keep', 'keep this stop'), '.'));
      form?.offer?.(b.rows);
    }
    making = false;
  };
  follow(path(system, `/departures?${new URLSearchParams({ stop })}`), {
    // Opening a directory's system can take a while the first time.
    patience: 60_000,
    after: ({ boards: [b] }) => {
      if (!b) return;
      keep(b);
      form?.offer?.(b.rows);
    },
    empty: () => [],
  });
  const s = await described;
  where(s.title);
  $('rail').append(about);
  const key = keyOf(s);
  if (key) $('rail').append(block('Its key', keySteps(key)));
}

if (system && stop) departures();
else if (system) stops();
else agencies();

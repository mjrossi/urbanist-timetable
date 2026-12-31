import { $, badge, credits, el, follow, load, Refusal, show } from './parts.js';

const params = new URLSearchParams(location.search);
const system = params.get('system');
const stop = params.get('stop');
const root = $('find');

const address = (o) => `/find?${new URLSearchParams(o)}`;
const path = (id, rest = '') => `/systems/${encodeURIComponent(id)}${rest}`;

function picked(text, href) {
  const a = el('a', '', 'Change');
  a.href = href;
  return el('div', 'picked', el('span', '', text), a);
}

function item(href, name, sub, side) {
  const a = el('a', '', el('strong', '', name), el('em', '', sub), el('span', 'side', ...side));
  a.href = href;
  return el('li', '', a);
}

const message = (text) => [el('p', 'none', text)];
const failure = (e) => message(e instanceof Refusal ? e.message : 'Can\u2019t reach Urbanist Timetable. Check that it is running, then search again.');

// field is a search that starts when typing stops. find returns what to show for
// it; a newer search cancels it.
function field({ id, label, hint, idle, busy, find }) {
  const input = el('input');
  Object.assign(input, { id, type: 'search', autocomplete: 'off', spellcheck: false, placeholder: hint, maxLength: 100, value: params.get('q') ?? '' });
  const l = el('label', '', label);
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
    const slow = setTimeout(() => show(results, message(long ? busy : 'Loading\u2026')), 300);
    let shown;
    try {
      shown = await (long ? find(q, mine.signal) : idle(mine.signal));
    } catch (e) {
      shown = failure(e);
    }
    clearTimeout(slow);
    if (mine.signal.aborted) return;
    show(results, shown);
    const n = results.querySelectorAll('li').length;
    $('found').textContent = !long ? '' : n ? `${n} found` : results.textContent;
  };
  input.addEventListener('input', () => {
    clearTimeout(timer);
    timer = setTimeout(search, 500);
  });
  input.addEventListener('keydown', (e) => e.key === 'Enter' && search());
  return { nodes: [l, input, results], input, search };
}

const results = (items) => {
  const ul = el('ul', '', ...items);
  ul.setAttribute('role', 'list');
  return ul;
};

function agencyItem(s) {
  const data = s.data === 'realtime' ? 'Live times' : 'Schedule only';
  const key = s.unset?.length || (s.needs?.length && !s.unset && s.source !== 'catalog') ? ', needs a key' : '';
  return item(address({ system: s.id }), s.title, s.place || s.id, [data + key]);
}

function agencies() {
  const f = field({
    id: 'agency',
    label: 'Agency or city',
    hint: 'Such as Boston or MTA',
    busy: 'Searching\u2026',
    idle: async (signal) => {
      const { systems } = await load('/systems', signal);
      return [el('p', 'none', 'Search by name or city, or pick a system that this project checks itself.'), results(systems.map(agencyItem))];
    },
    find: async (q, signal) => {
      const r = await load(`/agencies?${new URLSearchParams({ q })}`, signal);
      const out = [];
      if (r.systems.length) out.push(results(r.systems.map(agencyItem)));
      else out.push(...message(`No agency found for \u201c${q}\u201d. ${r.suggestion ? `Did you mean \u201c${r.suggestion}\u201d?` : 'Try the city, or the agency\u2019s full name.'}`));
      if (r.more) out.push(...message(`${r.more} more. Add a word to narrow the search.`));
      for (const p of r.problems ?? []) out.push(...message(p));
      if (r.credits) out.push(credits(r.credits));
      return out;
    },
  });
  root.append(...f.nodes);
  f.input.focus();
  f.search();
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
  return item(address({ system, stop: s.id }), s.name, sub, tags(s.lines));
}

async function describe() {
  try {
    return await load(path(system));
  } catch (e) {
    return { title: system, failed: e };
  }
}

async function stops() {
  const s = await describe();
  root.append(picked(s.title, '/find'));
  if (s.failed) {
    root.append(...failure(s.failed));
    return;
  }
  if (s.unset?.length) {
    const from = s.key_info || s.info_url;
    const p = el('p', 'none', `Live times need ${s.unset.join(' and ')}, which ${s.unset.length > 1 ? 'are' : 'is'} not set where Urbanist Timetable runs.`);
    if (from && /^https?:/.test(from)) {
      const a = el('a', '', 'Get a key');
      a.href = from;
      a.target = '_blank';
      a.rel = 'noreferrer';
      p.append(' ', a);
    }
    root.append(p);
  }
  const f = field({
    id: 'stop',
    label: 'Stop',
    hint: 'Part of its name, or its ID',
    busy: 'Searching. The first search can take a few minutes, while the schedule downloads.',
    idle: async () => message('Type part of the stop\u2019s name.'),
    find: async (q, signal) => {
      const r = await load(path(system, `/stops?${new URLSearchParams({ q })}`), signal);
      if (!r.stops.length) return message(`No stop found for \u201c${q}\u201d. ${r.suggestion ? `Did you mean \u201c${r.suggestion}\u201d?` : 'Try fewer words, or only the start of one.'}`);
      const out = [results(r.stops.map(stopItem))];
      if (r.more) out.push(...message(`${r.more} more. Add a word to narrow the search.`));
      const station = r.stops.find((s) => s.station);
      if (station && !r.stops.some((s) => !s.station)) out.push(...message(`For one direction, search for a station\u2019s ID, such as ${station.id}, and pick a platform.`));
      return out;
    },
  });
  root.append(...f.nodes);
  $('after').append(credits(s.credits));
  f.input.focus();
  f.search();
}

async function departures() {
  root.append(picked(system, address({ system })), Object.assign(el('div', 'boards'), { id: 'boards' }));
  // An ID with other characters is not safe to paste into a shell.
  const plain = [system, stop].every((id) => /^[\w.:~-]+$/.test(id) && !id.startsWith('-'));
  const add = el('div', 'add', el('p', '', 'To keep this stop on the Departures page, run this where Urbanist Timetable runs. It shows there within a minute.'), el('pre', '', el('code', '', `urbanist-timetable config add --system ${system} --stop ${stop}`)));
  follow(path(system, `/departures?${new URLSearchParams({ stop })}`), {
    after: (data) => (plain && !data.boards[0]?.error ? [add.cloneNode(true)] : []),
    empty: () => [],
  });
  const s = await describe();
  root.firstChild.firstChild.textContent = s.title;
}

if (system && stop) departures();
else if (system) stops();
else agencies();

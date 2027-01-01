// What the pages share: boards, credits and the state of the connection.

// hosted is a site with accounts, whose readers do not run it.
export const hosted = 'hosted' in document.documentElement.dataset;

export const $ = (id) => document.getElementById(id);

// el makes an element. Text goes in as text nodes, never as HTML, because it
// comes from feeds.
export function el(tag, cls, ...kids) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...kids);
  return e;
}

const roman = (n) => [[10, 'x'], [9, 'ix'], [5, 'v'], [4, 'iv'], [1, 'i']].reduce((out, [value, letters]) => {
  for (; n >= value; n -= value) out += letters;
  return out;
}, '');

// numeral is decoration: the heading beside it says what follows.
export function numeral(n) {
  const e = el('span', 'num', `${roman(n)}.`);
  e.setAttribute('aria-hidden', 'true');
  return e;
}

// crumbs say where this page is, the last of them the page itself.
export function crumbs(...kids) {
  $('crumbs').replaceChildren(...kids.flatMap((kid, i) => (i ? [el('span', 'sep', '\u203a'), kid] : [kid])));
}

// put leaves a text that has not changed alone, with what is selected in it.
const put = (id, text) => $(id).textContent !== text && ($(id).textContent = text);

const dateline = () => put('today', new Date().toLocaleDateString('en', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }));
dateline();

export const notice = (title, body, ...more) => el('div', 'notice', el('b', '', title), ...(body ? [el('p', '', body)] : []), ...more);

const noticeTime = 10_000;

// passing takes a notice away after a while, but not from under a pointer or the
// focus. It returns the notice.
function passing(e) {
  const leaves = () => {
    if (!e.isConnected) return;
    if (e.matches(':hover, :focus-within')) setTimeout(leaves, 2000);
    else e.remove();
  };
  setTimeout(leaves, noticeTime);
  return e;
}

// show puts kids in root only where they differ, so that a refresh does not
// undo a selection or move focus.
export function show(root, kids) {
  const old = [...root.childNodes];
  kids.forEach((kid, i) => {
    if (!old[i]) root.append(kid);
    else if (!old[i].isEqualNode(kid)) old[i].replaceWith(kid);
  });
  old.slice(kids.length).forEach((e) => e.remove());
}

export class Refusal extends Error {
  constructor({ detail, field }, status, wait) {
    super(detail);
    this.status = status;
    this.field = field;
    // The milliseconds to wait before asking again, if the server said.
    this.wait = wait;
  }
}

// load reads the API, as JSON or as the text of another type. A Refusal has the
// server's own explanation; any other error is a server that did not answer.
export const load = (path, signal, as) => ask(path, { signal, as });

// send changes the version of the configuration that was read.
export const send = (method, path, version, body) =>
  ask(path, {
    method,
    signal: AbortSignal.timeout(60_000),
    headers: { 'If-Match': version, 'Content-Type': 'application/json' },
    body: body && JSON.stringify(body),
  });

// post changes something of the account, which has no version.
export const post = (method, path, body) =>
  ask(path, { method, signal: AbortSignal.timeout(60_000), headers: { 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) });

// unanswered is for a server that did not answer, with what to do next.
export const unanswered = (next) => `Can\u2019t reach Urbanist Timetable. ${hosted ? 'Check your connection' : 'Check that it is running'}, then ${next}.`;

const signedOut = 'You are signed out, so nothing was saved. What you typed is still here.';

// gone leads someone who is signed out to the front door, unless the page has
// something unsaved and stops the event. It reports whether the page is left.
function gone() {
  if (['/welcome', '/join'].includes(location.pathname)) return false;
  if (!dispatchEvent(new Event('signed-out', { cancelable: true }))) return false;
  location.replace('/welcome');
  return true;
}

// Back can bring up a page as it was left, of someone who has signed out since.
if (hosted) {
  addEventListener('pageshow', (e) => {
    if (!e.persisted) return;
    document.documentElement.hidden = true;
    location.reload();
  });
}

async function ask(path, { headers, as = 'json', ...options }) {
  const r = await fetch(`/api/v1${path}`, { ...options, headers: { Accept: 'application/json', ...headers } });
  const type = r.headers.get('Content-Type') ?? '';
  if (hosted && r.status === 401) {
    if (!options.method && gone()) return new Promise(() => {});
    throw new Refusal({ detail: signedOut }, 401);
  }
  if (r.status === 204) return null;
  if (!r.ok) throw new Refusal(type.includes('json') ? await r.json() : { detail: `The server answered ${r.status}.` }, r.status, Number(r.headers.get('Retry-After')) * 1000 || undefined);
  if (!type.includes(as)) throw new Error('not the API');
  return as === 'json' ? r.json() : r.text();
}

// Dark or white text, whichever contrasts more with the line's color.
function inkOn(color) {
  const [r, g, b] = [1, 3, 5]
    .map((i) => parseInt(color.slice(i, i + 2), 16) / 255)
    .map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  const y = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  return 1.05 / (y + 0.05) >= (y + 0.05) / 0.058 ? '#ffffff' : '#1b1712';
}

export function badge(line) {
  const b = el('span', line.color ? 'badge' : 'badge blank', line.name);
  if (line.color) {
    b.style.backgroundColor = line.color;
    b.style.color = inkOn(line.color);
  }
  return b;
}

export function link(href, text) {
  const a = el('a', '', text);
  a.href = href;
  return a;
}

// button is a link that looks like one.
export const button = (href, text) => Object.assign(link(href, text), { className: 'button' });

// linkField shows a link to copy by hand.
export function linkField(url, label) {
  const field = Object.assign(el('input', 'link'), { type: 'text', readOnly: true, value: url });
  field.setAttribute('aria-label', label);
  field.addEventListener('focus', () => field.select());
  return field;
}

// copier is a button that copies url. refused is for a browser that does not
// allow it.
export function copier(text, url, refused) {
  const b = Object.assign(el('button', '', text), { type: 'button' });
  b.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(url);
      b.textContent = 'Copied';
    } catch {
      refused();
    }
  });
  return b;
}

// block is a part of the column beside the main one.
export const block = (title, ...kids) => el('section', 'block', el('h2', 'label', title), ...kids);

// outside is a link to another site, or nothing for an address that is not one.
export function outside(href, text) {
  if (!/^https?:/.test(href ?? '')) return '';
  const a = link(href, text);
  a.target = '_blank';
  a.rel = 'noreferrer';
  return a;
}

// leave keeps what to say for the page that opens next. With replace, Back does
// not return to this one.
export function leave(message, href, { replace = false } = {}) {
  try {
    sessionStorage.setItem('flash', JSON.stringify(message));
  } catch {
    // Without storage the next page only shows the result.
  }
  if (replace) location.replace(href);
  else location.assign(href);
}

export function arrive() {
  try {
    const message = JSON.parse(sessionStorage.getItem('flash'));
    sessionStorage.removeItem('flash');
    return message;
  } catch {
    return null;
  }
}

// aftermath is what a saved change r still needs from the reader.
export function aftermath(r) {
  const out = [...(r.notes ?? [])];
  if (r.unset?.length) {
    const many = r.unset.length > 1;
    out.push(`${r.unset.join(' and ')} ${many ? 'are' : 'is'} not set where Urbanist Timetable runs. Set ${many ? 'them' : 'it'} there and restart it. Until then, only what needs ${many ? 'them' : 'it'} goes without.`);
  }
  return out;
}

// flash shows said, which arrive returned, with more after its text. It closes by
// itself unless something is left to do.
export function flash(said, ...more) {
  const left = [...said.notes.map((n) => el('p', '', n)), ...(said.key ? [keySteps(said.key)] : [])];
  const told = notice(said.text, '', ...more, ...left);
  $('flash').append(left.length ? told : passing(told));
}

// keySteps says how to give a system the key that it lacks. key has the
// variables that are not set, where to get one, and whether the timetable works
// without.
export function keySteps({ unset, url, schedule }) {
  const many = unset.length > 1;
  const get = many ? 'Get the keys' : 'Get a key';
  return el(
    'div',
    'keys',
    el('p', '', el('b', '', many ? 'Live times need keys.' : 'Live times need a key.'), ` Until ${many ? 'they are' : 'it is'} set, ${schedule ? 'you get the timetable' : 'there are no times'}.`),
    el(
      'ol',
      '',
      el('li', '', outside(url, get) || `${get} from the agency`, '.'),
      el('li', '', `Add ${many ? 'them' : 'it'} where Urbanist Timetable runs:`, ...unset.map((v) => el('code', '', `${v}=your-${many ? 'value' : 'key'}`))),
      el('li', '', 'Restart it. With Docker Compose, list it under ', el('code', 'in', 'environment'), ' in ', el('code', 'in', 'compose.yaml'), ' and run ', el('code', 'in', 'docker compose up -d'), '.'),
    ),
  );
}

const minute = 60_000;
const refreshEvery = 30_000;

// A time such as 2027-01-04T11:49:10-05:00 reads as the stop's own clock.
const clockOf = (at) => at.slice(11, 16);

// dayAt is the date at the stop, whose offset at has, at the time ms.
function dayAt(ms, at) {
  const [, sign, h, m] = /([+-])(\d\d):(\d\d)$/.exec(at) ?? ['', '+', '00', '00'];
  return new Date(ms + (sign === '-' ? -1 : 1) * (h * 60 + +m) * minute);
}

function wait(d, now, longWaits) {
  const minutes = Math.max(0, Math.floor((Date.parse(d.at) - now) / minute));
  if (minutes < 60 || longWaits === 'minutes') {
    return { big: minutes ? String(minutes) : 'now', unit: minutes ? 'min' : '', said: minutes ? `${minutes} ${minutes === 1 ? 'minute' : 'minutes'}` : 'now' };
  }
  const day = dayAt(Date.parse(d.at), d.at);
  const today = dayAt(now, d.at).toISOString().slice(0, 10) === day.toISOString().slice(0, 10);
  const text = (today ? '' : day.toLocaleDateString('en', { weekday: 'short', timeZone: 'UTC' }) + ' ') + clockOf(d.at);
  return { big: text, unit: '', said: `at ${text}`, clock: true };
}

function time(d, i, now, longWaits) {
  const w = wait(d, now, longWaits);
  const cls = ['time', i ? 'later' : 'first', w.clock ? 'clock' : w.big === 'now' ? 'now' : '', d.live ? '' : 'sched', d.canceled ? 'cut' : ''];
  const shown = el('span', '', w.big);
  shown.setAttribute('aria-hidden', 'true');
  const said = w.said + (d.canceled ? ', canceled' : d.live ? '' : ', from the schedule');
  const out = [el('span', cls.filter(Boolean).join(' '), shown, el('span', 'sr', `${said}. `))];
  // A first time on the clock takes the unit's column too.
  if (!i && !w.clock) {
    const unit = el('small', 'unit', w.unit);
    unit.setAttribute('aria-hidden', 'true');
    out.push(unit);
  }
  return out;
}

const ageOf = (ms) => {
  const n = Math.floor(ms / minute);
  if (n >= 60) return 'more than an hour';
  return n < 1 ? 'less than a minute' : n === 1 ? '1 minute' : `${n} minutes`;
};

// More times than this would leave no room for the destination.
const most = 6;

// row fills the board's columns, also those it has no departures for.
function row(r, twoWay, columns, now, longWaits) {
  const times = r.departures.slice(0, columns).flatMap((d, i) => time(d, i, now, longWaits));
  for (let i = r.departures.length; i < columns; i++) times.push(el('span', 'later'));
  const dest = r.headsign + (twoWay && r.direction ? ` (${r.direction})` : '');
  return el('li', 'row', badge(r.line), el('div', 'dest', dest || '\u2014'), ...times);
}

// stopClock is the clock of b at now: the one in its answer, moved on by the
// minutes since.
function stopClock(b, now) {
  const [, h, m, zone] = /^(\d\d):(\d\d)(.*)$/.exec(b.clock) ?? [];
  if (!h) return '';
  const passed = Math.floor(now / minute) - Math.floor(Date.parse(b.at) / minute);
  const at = (((h * 60 + +m + passed) % 1440) + 1440) % 1440;
  return [Math.floor(at / 60), at % 60].map((n) => String(n).padStart(2, '0')).join(':') + zone;
}

const list = (words) => words.join(' and ');

// board draws b as it is at now, the server's time in milliseconds, from an
// answer that is age old. It has a number when it is one of several.
function board(b, now, longWaits, age, number, notes) {
  const heading = el('h2', '', b.title, ...marks(b, notes));
  const where = [...(b.name ? [el('i', '', b.name)] : []), stopClock(b, now)];
  if (b.name) heading.id = `board-${b.name}`;
  const out = el('section', 'board', el('header', '', ...(number ? [numeral(number)] : []), heading, el('div', 'where', ...where)));
  const say = (text) => out.append(el('p', 'msg', text));
  const rows = b.rows
    .map((r) => ({ ...r, departures: r.departures.filter((d) => Date.parse(d.at) - now > -minute / 4) }))
    .filter((r) => r.departures.length);
  const known = Date.parse(b.as_of ?? b.at);
  // Counted to the answer and not to now, or the note would come and go
  // between refreshes.
  const late = b.as_of ? Date.parse(b.seen ?? b.at) - known : 0;
  if (b.failed) say(`${b.failed} ${rows.length ? `These times are ${ageOf(now - known)} old.` : ''}`);
  if (b.loading) say('Loading. The first time can take a few minutes, while the schedule downloads.');
  else if (b.error) say(b.error);
  else if (rows.length) {
    const key = (r) => `${r.line.name}\n${r.headsign}`;
    const ul = el('ul', 'rows');
    ul.setAttribute('role', 'list');
    const columns = Math.min(most, Math.max(...rows.map((r) => r.departures.length)));
    out.style.gridTemplateColumns = `auto minmax(0, 1fr) repeat(${columns + 1}, auto)`;
    for (const r of rows) ul.append(row(r, rows.filter((o) => key(o) === key(r)).length > 1, columns, now, longWaits));
    out.append(ul);
    if (!b.failed && late > minute) say(`These live times are ${ageOf(late)} old, so they may not be real time.`);
  } else if (b.rows.length || age > refreshEvery * 3) {
    if (!b.failed) say('These times have passed. Waiting for new ones.');
  } else {
    say(`No departures in the next ${b.window_minutes} minutes.${b.next ? ` Next at ${b.next}.` : ''}`);
    if (b.hidden) say(`This board's lines, directions or destinations leave out ${b.hidden} others.`);
  }
  for (const s of b.schedule_only ?? []) {
    if (!s.vars) {
      say('From the schedule only: live times are not available here yet.');
      continue;
    }
    const unset = `${s.vars.length > 1 ? 'are' : 'is'} not set where Urbanist Timetable runs`;
    if (b.error) say(`${list(s.vars)} ${unset}, so only the schedule was tried.`);
    else say(`From the schedule only: live times need ${list(s.vars)}, which ${unset}.`);
  }
  for (const p of b.problems ?? []) say(p);
  return out;
}

// how says in a few words where departures come from.
const how = {
  schedule: 'Timetable file, no live times',
  feeds: 'Timetable file and live feeds',
  service: 'The agency\u2019s own live service',
  transitland: 'Transitland, which limits requests',
  demo: 'Made-up times, to try things out',
};

export const obtained = (via) => how[via] ?? 'A source of its own';

// listed puts the sources of boards in a list, once each. Where there are several,
// each has a letter that stands beside its boards' names, like the notes of a
// printed timetable.
function listed(boards) {
  const out = new Map();
  for (const s of boards.flatMap((b) => b.sources ?? [])) {
    const key = noteOf(s);
    const known = out.get(key);
    if (known) known.spare &&= !!s.fallback;
    else out.set(key, { ...s, spare: !!s.fallback });
  }
  if (out.size > 1) [...out.values()].forEach((s, i) => (s.letter = String.fromCharCode(97 + (i % 26))));
  return out;
}

const noteOf = (s) => JSON.stringify([s.via, s.credit ?? s.title]);

// marks are the letters of the sources that b's times are from, or while it has
// none, of those that it reads first.
function marks(b, notes) {
  const sources = b.sources ?? [];
  const used = sources.filter((s) => s.used);
  const from = used.length ? used : sources.filter((s) => !s.fallback);
  return [...new Set(from.map((s) => notes.get(noteOf(s))))]
    .filter((s) => s?.letter)
    .map((s) => {
      const a = link(`#source-${s.letter}`, s.letter);
      a.className = 'mark';
      a.title = `${s.title}: ${obtained(s.via)}`;
      a.setAttribute('aria-label', `Source ${s.letter}, ${s.title}`);
      return a;
    });
}

// imprint is a source's note at the foot of the page. The credit already names
// Transitland.
function imprint(s) {
  const p = el('p', '', ...(s.letter ? [el('b', 'letter', s.letter)] : []), s.credit?.text ?? `${s.title}.`, ' ', el('span', 'how', `${s.via === 'transitland' ? 'Requests are limited by the month' : obtained(s.via)}.${s.spare ? ' Only used when another source fails.' : ''}`), ' ', outside(s.credit?.url, s.credit?.label || 'Terms'));
  if (s.letter) p.id = `source-${s.letter}`;
  return p;
}

function legend() {
  const sign = (cls, mark, text) => el('li', '', el('span', `sign ${cls}`, mark), el('span', '', text));
  const signs = el('ul', 'signs', sign('', '7', 'Minutes until it leaves, live'), sign('sched', '7*', 'From the schedule, not live'), sign('cut', '7', 'Canceled'));
  signs.setAttribute('role', 'list');
  return el('div', 'key', el('h2', 'label', 'Explanation of signs'), signs);
}

// Boards are in one column or two. Each keeps its column, so that one that
// grows or empties does not move the others across.
const wide = matchMedia('(min-width: 900px)');

function lay(root, boards) {
  const n = wide.matches && boards.length > 1 ? 2 : 1;
  if (root.children.length !== n || root.firstChild.className !== 'col') root.replaceChildren(...Array.from({ length: n }, () => el('div', 'col')));
  [...root.children].forEach((col, i) => show(col, boards.filter((_, j) => j % n === i)));
}

// sources credits the data on the page, in its foot. notes are instead of list
// where it is known how each source is read.
export function sources(list, notice, notes) {
  const said = notes?.size ? [...notes.values()].map(imprint) : (list ?? []).map((c) => el('p', '', c.text, ' ', outside(c.url, c.label || 'Terms')));
  if (notice) said.push(el('p', '', notice));
  show($('sources'), said);
  $('sources').parentElement.hidden = !said.length;
}

// A browser knows the short names of zones only for some languages: in American
// English, Lisbon has just its offset. British English has Europe's.
const zoneName = (date) => {
  const named = (locale) => new Intl.DateTimeFormat(locale, { timeZoneName: 'short' }).formatToParts(date).find((p) => p.type === 'timeZoneName').value;
  const own = named([]);
  return [own, ...['en-GB', 'en-US', 'en-AU'].map(named)].find((n) => !/[+\-\u2212]/.test(n)) ?? own.replace(/[+-]0$/, '');
};

// zoned is the time at ms on the reader's clock, with its zone.
const zoned = (ms) => {
  const date = new Date(ms);
  return `${date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })} ${zoneName(date)}`;
};

const loadingEvery = 3_000;
// Older times than this do more harm than an error alone.
const keepFor = 10 * minute;

// follow keeps the boards at path up to date while the page is visible, and
// counts down in between. A failed refresh keeps what is shown. The server has
// patience milliseconds to answer. after is called with each answer shown, and
// empty gives what stands where there are no boards.
export function follow(path, { after, empty, patience = 20_000 }) {
  let data;
  let got = 0;
  let asked = 0;
  let timer;
  let held = 0; // until when the server wants no requests
  let trouble = '';
  let done = false;

  const draw = () => {
    const age = Date.now() - got;
    if (data) {
      const now = Date.parse(data.at) + age;
      const notes = listed(data.boards);
      const boards = data.boards.map((b, i) => board(b, now, data.long_waits, age, data.boards.length > 1 && i + 1, notes));
      if (data.error) boards.push(el('p', 'notice', data.error));
      if ($('before')) show($('before'), data.notice_error ? [el('p', 'notice', data.notice_error)] : []);
      lay($('boards'), boards.length ? boards : empty(data));
      after(data);
      show($('after'), data.boards.length && !data.error ? [legend()] : []);
      sources(data.credits, data.notice, notes);
      put('updated', zoned(got));
    }
    $('connection').hidden = !trouble;
    put('connection-what', trouble);
    $('live').hidden = !data && !trouble;
    $('live').classList.toggle('off', !!trouble);
    put('live', trouble ? 'Not connected' : 'Connected');
    dateline();
    $('connection-age').textContent = `${data ? `These times are ${ageOf(age)} old. ` : ''}${held > Date.now() ? 'The page tries again by itself.' : 'Trying again every 30 seconds.'}`;
  };

  // keep gives each board the time of its answer, and puts back what it had
  // while the next one is loading or has failed, with the time of that next
  // answer as seen. The configuration can change in between, and with it the
  // board's stops.
  const keep = (next) => {
    const id = (b) => JSON.stringify([b.name, b.stops]);
    next.boards = next.boards.map((b) => {
      const old = data?.boards.find((o) => id(o) === id(b));
      const fresh = { ...b, at: next.at };
      if (!old?.rows.length || !(b.loading || b.error)) return fresh;
      if (Date.parse(next.at) - Date.parse(old.at) > keepFor) return fresh;
      return { ...old, failed: b.error, seen: next.at };
    });
    return next;
  };

  const refresh = async () => {
    clearTimeout(timer);
    if (document.hidden || done) return;
    asked = Date.now();
    const mine = asked;
    let pause = refreshEvery;
    try {
      const next = await load(path, AbortSignal.timeout(patience));
      if (mine !== asked) return;
      if (next.boards.some((b) => b.loading || b.refreshing)) pause = loadingEvery;
      data = keep(next);
      got = Date.now();
      trouble = '';
    } catch (e) {
      if (mine !== asked) return;
      if (!data && e instanceof Refusal && e.status < 500 && e.status !== 429) {
        // Asking again gets the same answer.
        clearInterval(ticking);
        done = true;
        show($('boards'), [el('p', 'none', e.message)]);
        return;
      }
      trouble = e instanceof Refusal ? e.message : 'Can\u2019t reach Urbanist Timetable.';
      if (e.wait) {
        pause = e.wait;
        held = Date.now() + pause;
      }
    }
    draw();
    timer = setTimeout(refresh, pause);
  };

  document.addEventListener('visibilitychange', () => {
    if (document.hidden || done) return;
    draw();
    clearTimeout(timer);
    timer = setTimeout(refresh, Math.max(0, Math.max(held, asked + refreshEvery / 2) - Date.now()));
  });
  wide.addEventListener('change', () => data && draw());
  const ticking = setInterval(() => document.hidden || (!data && !trouble) || draw(), 1000);
  show($('boards'), [el('p', 'none', 'Loading departures\u2026')]);
  refresh();
}

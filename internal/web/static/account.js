import { $, arrive, block, button, crumbs, el, flash, leave, link, load, notice, numeral, post, Refusal, unanswered } from './parts.js';

const root = $('page');
crumbs(link('/settings', 'Settings'), el('b', '', 'Your account'));

const day = (at) => {
  const date = new Date(at);
  const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) / 86_400_000);
  return days < 1 ? 'today' : days === 1 ? 'yesterday' : date.toLocaleDateString('en', { day: 'numeric', month: 'long', year: 'numeric' });
};

const act = (text, cls = '') => Object.assign(el('button', cls, text), { type: 'button' });
const part = (n, title, ...kids) => el('section', 'part', el('div', 'break', numeral(n), el('h2', 'title', title)), ...kids);

const problem = el('div');
problem.setAttribute('role', 'alert');

// doing runs what a button asks for, and says it when that fails.
async function doing(b, work) {
  b.disabled = true;
  problem.replaceChildren();
  try {
    await work();
  } catch (e) {
    if (e instanceof Refusal && e.status === 401) return location.replace('/welcome');
    problem.replaceChildren(notice(e instanceof Refusal ? e.message : unanswered('try again')));
    problem.scrollIntoView({ block: 'nearest' });
  }
  b.disabled = false;
}

const signOut = () => post('DELETE', '/session').then(() => location.replace('/welcome'));

function deviceRow(d) {
  const b = act('Sign out');
  b.setAttribute('aria-label', d.current ? 'Sign out this device' : `Sign out ${d.device}`);
  b.addEventListener('click', () =>
    doing(b, async () => {
      if (d.current) return signOut();
      await post('DELETE', `/account/sessions/${d.id}`);
      return draw();
    }),
  );
  const used = d.current ? 'This device' : `Last used ${day(d.seen)}`;
  return el('li', '', el('div', '', el('strong', '', d.device), el('em', '', `${used}. Signed in ${day(d.created)}.`)), b);
}

function adding() {
  const box = el('div');
  const b = act('Add a device', 'primary');
  b.addEventListener('click', () =>
    doing(b, async () => {
      const { url } = await post('POST', '/account/links');
      const field = Object.assign(el('input', 'link'), { type: 'text', readOnly: true, value: url });
      field.setAttribute('aria-label', 'Link for the other device');
      field.addEventListener('focus', () => field.select());
      const copy = act('Copy', 'primary');
      copy.addEventListener('click', async () => {
        try {
          await navigator.clipboard.writeText(url);
          copy.textContent = 'Copied';
        } catch {
          field.focus();
        }
      });
      box.replaceChildren(el('p', 'lead', 'Open this link on the other device. It works once, for 15 minutes, and signs in whoever opens it, so send it only to yourself.'), field, el('div', 'actions', copy));
      b.textContent = 'Make another link';
      b.className = '';
      field.focus();
    }),
  );
  return [box, b];
}

function removal(name) {
  const box = el('div');
  const ask = act('Delete account');
  const idle = () => box.replaceChildren(el('p', '', 'Your boards and your name go, and every device is signed out. This cannot be undone.'), ask);
  ask.addEventListener('click', () => {
    const typed = Object.assign(el('input'), { type: 'text', autocomplete: 'off', spellcheck: false });
    const label = el('label', 'field', el('span', 'label', `Type ${name} to delete the account`), typed);
    const yes = act('Delete it', 'primary');
    const no = act('Keep it');
    no.addEventListener('click', () => {
      idle();
      ask.focus();
    });
    yes.addEventListener('click', () =>
      doing(yes, async () => {
        await post('DELETE', '/account', { name: typed.value.trim() });
        leave({ text: 'The account is deleted.', notes: [] }, '/welcome');
      }),
    );
    box.replaceChildren(label, el('div', 'actions', yes, no));
    typed.focus();
  });
  idle();
  return box;
}

async function draw() {
  let me;
  try {
    me = await load('/account', AbortSignal.timeout(20_000));
  } catch (e) {
    root.replaceChildren(el('div', 'head', el('h1', '', 'Your account')), notice(e instanceof Refusal ? e.message : unanswered('load this page again')));
    return;
  }
  const devices = el('ul', 'devices', ...me.devices.map(deviceRow));
  devices.setAttribute('role', 'list');
  const [link, add] = adding();
  const row = el('div', 'actions', add);
  if (me.devices.length > 1) {
    const others = act('Sign out all others');
    others.addEventListener('click', () => doing(others, () => post('DELETE', '/account/sessions').then(draw)));
    row.append(others);
  }
  const save = button('/api/v1/account/export', 'Download your boards');
  save.download = '';
  const danger = part(3, 'Delete this account', removal(me.name));
  danger.classList.add('danger');
  const main = el(
    'div',
    '',
    problem,
    part(1, 'Your devices', devices, link, row),
    part(2, 'Your boards', el('p', 'lead', 'As a file for your own Urbanist Timetable, if you ever want to run one.'), save),
    danger,
  );
  const kept = block('What is kept', el('p', '', 'Your name, your boards, and for each device its kind and when it was last used. Backups keep deleted accounts for up to 30 days.'), el('p', '', 'The person who runs this site can see all of it.'));
  const lost = block('Lost a device?', el('p', '', 'Sign it out here. That also cancels every link that was not used yet.'));
  root.replaceChildren(el('div', 'head', el('h1', '', me.name), el('p', 'deck', 'Your account and the devices that are signed in to it.')), el('div', 'spread', main, el('aside', 'rail', lost, kept)));
}

const said = arrive();
if (said) flash(said);
await draw();

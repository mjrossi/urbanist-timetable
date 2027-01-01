import { $, button, el, leave, load, notice, post, Refusal, unanswered } from './parts.js';

const root = $('page');
const card = (title, ...kids) => root.replaceChildren(el('div', 'spread', el('div', 'welcome lookup', el('div', 'label', '\u00a7 Your invitation'), el('h1', '', title), ...kids)));

async function offer(link) {
  const go = Object.assign(el('button', 'primary', 'Sign in on this device'), { type: 'button', disabled: true });
  const problem = el('div');
  problem.setAttribute('role', 'alert');
  const now = el('div');
  card('Sign in to your timetable.', el('p', '', 'The link works once. This device then stays signed in.'), now, problem, el('div', 'actions', go));
  // Nothing is sent before this, so a preview of the link does not use it up.
  go.addEventListener('click', async () => {
    go.disabled = true;
    problem.replaceChildren();
    try {
      const { name } = await post('POST', '/session', { link });
      leave({ text: `Signed in as ${name}.`, notes: [] }, '/', { replace: true });
    } catch (e) {
      go.disabled = false;
      problem.replaceChildren(notice(e instanceof Refusal ? e.message : unanswered('try again')));
    }
  });
  try {
    const { name } = await load('/account', AbortSignal.timeout(10_000));
    now.replaceChildren(notice(`This browser is signed in as ${name}.`, 'Signing in with this link replaces that.', el('div', 'actions', button('/', `Stay with ${name}`))));
  } catch (e) {
    if (!(e instanceof Refusal && e.status === 401)) now.replaceChildren(notice('It could not be checked whether an account is open in this browser.', 'If one is, signing in with this link replaces it.'));
  }
  // Not before, since this ends the session of the account that is open.
  go.disabled = false;
}

// The link leaves the address, so that it does not stay in the history.
function read() {
  const link = location.hash.slice(1);
  if (link) {
    history.replaceState(null, '', '/join');
    offer(link);
  } else if (!root.childElementCount) card('Open your link again.', el('p', '', 'This page needs the whole link that you were sent. Open it from the message, or copy all of it.'));
}

addEventListener('hashchange', read);
read();

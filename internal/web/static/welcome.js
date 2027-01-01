import { $, arrive, block, el, flash } from './parts.js';

const cities = ['New York: the subway and buses', 'Boston: the MBTA', 'Chicago: the CTA', 'San Francisco Bay Area: BART'];
const list = el('ul', 'plain', ...cities.map((c) => el('li', '', c)));
list.setAttribute('role', 'list');

const card = el(
  'div',
  'welcome lookup',
  el('div', 'label', '\u00a7 By invitation'),
  el('h1', '', 'Your next train or bus, on every device.'),
  el('p', '', 'Keep the stops you use, and see what leaves from them next. The same boards are on your phone, your computer and the tablet in the hall.'),
  el('p', '', 'You need an invitation. Ask the person who runs this site for a link.'),
);
const back = block('Been here before?', el('p', '', 'On a device that is still signed in, open Settings, then Your account, and choose Add a device. If there is none, ask for a new link.'));
const notice = el('p', '', 'Urbanist Timetable is not affiliated with or endorsed by these agencies. Times can be late, wrong or missing.');
const said = arrive();
if (said) flash(said);
$('page').append(el('div', 'spread', card, el('aside', 'rail', back, block('Where it works', list, notice))));

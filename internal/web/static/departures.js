import { el, follow } from './parts.js';

const link = (href, text) => {
  const a = el('a', '', text);
  a.href = href;
  return a;
};

follow('/departures', {
  after: () => [],
  empty: (data) =>
    data.configured
      ? []
      : [
          el(
            'div',
            'welcome',
            el('h2', '', 'Add your first board'),
            el('p', '', 'A board is a stop whose departures show here, and on the clock if you have one. ', link('/find', 'Find a stop'), ', then add it where Urbanist Timetable runs:'),
            el('pre', '', el('code', '', 'urbanist-timetable config add')),
            el('p', '', 'Restart it to see the board here.'),
          ),
        ],
});

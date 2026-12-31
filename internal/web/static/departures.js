import { $, arrive, el, follow, link } from './parts.js';

const said = arrive();
let scroll = said?.board;

if (said) {
  const more = said.board ? [' ', link(`/settings?${new URLSearchParams({ board: said.board })}`, 'Change its settings')] : [];
  $('flash').append(el('div', 'notice', el('b', '', said.text), ...more, ...said.notes.map((n) => el('p', '', n))));
}

follow('/departures', {
  after: () => {
    const added = scroll && document.getElementById(`board-${scroll}`);
    // With notes, those come first.
    if (added && !said.notes.length) added.closest('section').scrollIntoView({ block: 'nearest' });
    scroll = null;
    return [];
  },
  empty: (data) =>
    data.configured
      ? []
      : [
          el(
            'div',
            'welcome',
            el('h2', '', 'Add your first board'),
            el('p', '', 'A board is a stop whose departures show here, and on the clock if you have one. ', link('/find', 'Find a stop'), ', then save it.'),
          ),
        ],
});

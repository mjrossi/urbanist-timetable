import { $, arrive, button, el, follow, link, notice } from './parts.js';

const said = arrive();
let scroll = said?.board;

if (said) {
  const more = said.board ? [' ', link(`/settings?${new URLSearchParams({ board: said.board })}`, 'Change its settings')] : [];
  $('flash').append(notice(said.text, '', ...more, ...said.notes.map((n) => el('p', '', n))));
}

follow('/departures', {
  after: () => {
    const added = scroll && document.getElementById(`board-${scroll}`);
    // With notes, those come first.
    if (added && !said.notes.length) added.closest('section').scrollIntoView({ block: 'nearest' });
    scroll = null;
  },
  empty: (data) =>
    data.configured
      ? []
      : [
          el(
            'div',
            'welcome lookup',
            el('div', 'label', '\u00a7 Nothing here yet'),
            el('h2', '', 'Add your first board.'),
            el('p', '', 'A board is a stop whose departures show here, and on the clock if you have one.'),
            el('div', 'actions', button('/find', 'Find a stop')),
          ),
        ],
});

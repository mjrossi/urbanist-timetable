// Sets the theme before the first paint, so that a stored choice never flashes
// the other one. It is not a module because those run after the first paint.
// The storage key and attribute are the same in every Urbanist site.
(() => {
  const root = document.documentElement;
  const read = () => {
    try {
      const v = localStorage.getItem('theme');
      return v === 'light' || v === 'dark' ? v : 'auto';
    } catch {
      return 'auto';
    }
  };
  const apply = (choice) => {
    if (choice === 'auto') root.removeAttribute('data-theme');
    else root.setAttribute('data-theme', choice);
    for (const meta of document.querySelectorAll('meta[name="theme-color"][data-scheme]')) {
      const scheme = meta.dataset.scheme;
      meta.media = choice === 'auto' ? `(prefers-color-scheme: ${scheme})` : scheme === choice ? 'all' : 'not all';
    }
  };
  apply(read());

  document.addEventListener('DOMContentLoaded', () => {
    const group = document.querySelector('.theme-toggle');
    let choice = read();
    const show = () => {
      for (const b of group.children) b.setAttribute('aria-pressed', b.dataset.themeChoice === choice);
    };
    const sync = () => {
      choice = read();
      apply(choice);
      show();
    };
    group.addEventListener('click', (e) => {
      const button = e.target.closest('button');
      if (!button) return;
      choice = button.dataset.themeChoice;
      try {
        if (choice === 'auto') localStorage.removeItem('theme');
        else localStorage.setItem('theme', choice);
      } catch {
        // Without storage the choice lasts as long as the page.
      }
      apply(choice);
      show();
    });
    addEventListener('storage', sync);
    addEventListener('pageshow', (e) => e.persisted && sync());
    show();
    group.hidden = false;
  });
})();

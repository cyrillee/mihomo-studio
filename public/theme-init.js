// Paints the theme before the bundle loads so a dark-mode visitor does not get
// a flash of the light palette on first render. Kept as an external same-origin
// script (rather than an inline <script> in index.html) so the SPA works under
// a strict Content-Security-Policy without 'unsafe-inline' in script-src.
(function () {
  try {
    var stored = localStorage.getItem('mihomo-ui-storage');
    var pref = (stored && JSON.parse(stored).state.theme) || 'system';
    if (
      pref === 'dark' ||
      (pref === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches)
    ) {
      document.documentElement.classList.add('dark');
    }
  } catch (e) {
    // Unreadable storage just means the default applies a moment later.
  }
})();

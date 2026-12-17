(() => {
  const root = document.documentElement;
  const night = document.getElementById('night');
  const system = matchMedia(night.media);
  const color = document.querySelector('meta[name="theme-color"]');
  const key = 'wzyrm-site-theme';
  root.dataset.loading = '';
  let preference;
  function read() {
    try { preference = localStorage.getItem(key); } catch {}
    apply();
  }

  function apply() {
    const dark = preference === 'dark' || (preference !== 'light' && system.matches);
    root.dataset.theme = dark ? 'dark' : 'light';
    night.media = dark ? 'all' : 'not all';
    color.content = dark ? '#0e0f12' : '#ffffff';
    const button = document.querySelector('.theme');
    if (!button) return;
    const label = dark ? 'Switch to light theme' : 'Switch to dark theme';
    button.setAttribute('aria-label', label);
    button.title = label;
    document.dispatchEvent(new Event('themechange'));
  }

  read();
  system.addEventListener('change', apply);
  window.addEventListener('pageshow', event => {
    if (event.persisted) read();
  });
  window.addEventListener('storage', event => {
    if (event.key !== key && event.key !== null) return;
    preference = event.newValue;
    apply();
  });
  document.addEventListener('DOMContentLoaded', () => {
    apply();
    delete root.dataset.loading;
    document.querySelector('.theme').addEventListener('click', () => {
      preference = root.dataset.theme === 'dark' ? 'light' : 'dark';
      try { localStorage.setItem(key, preference); } catch {}
      apply();
    });
  });
})();

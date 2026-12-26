import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';

document.documentElement.style.removeProperty('background-color');
// Older Android shells also pad the WebView but still report the system bars to CSS.
if (window.WzyrmAndroid || /wzyrm-android\//i.test(navigator.userAgent)) {
  document.documentElement.dataset.nativeInsets = '';
}
const target = document.getElementById('app');
if (target) {
  try {
    mount(App, { target });
  } catch (err) {
    document.getElementById('wzyrm-custom-theme')?.remove();
    const root = document.documentElement;
    root.dataset.theme = 'light';
    delete root.dataset.customTheme;
    root.classList.remove('dark');
    root.style.colorScheme = 'light';

    const message = err instanceof Error ? err.stack || err.message : String(err);
    const surface = document.createElement('div');
    surface.style.cssText =
      'position:fixed;inset:0;z-index:2147483647;padding:24px;font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text",system-ui,sans-serif;color:#18181b;background:#ffffff;overflow:auto';
    const heading = document.createElement('h2');
    heading.style.cssText = 'margin:0 0 8px;font-size:16px;font-weight:600;color:#18181b';
    heading.textContent = 'wzyrm failed to start';
    const actions = document.createElement('div');
    actions.style.cssText = 'margin:12px 0 16px;display:flex;gap:8px;flex-wrap:wrap';
    const safeBtn = document.createElement('button');
    safeBtn.type = 'button';
    safeBtn.style.cssText =
      'padding:6px 12px;border-radius:6px;border:1px solid #ccccd6;background:#1f1f23;color:#ffffff;font:500 12px/1.3 -apple-system,system-ui,sans-serif;cursor:pointer';
    safeBtn.textContent = 'Open Without Custom Theme';
    safeBtn.addEventListener('click', () => {
      const next = new URL(window.location.href);
      next.searchParams.set('safe-theme', '1');
      window.location.replace(next.toString());
    });
    actions.append(safeBtn);
    const details = document.createElement('pre');
    details.style.cssText =
      'font:12px ui-monospace,"SF Mono",monospace;color:#52525b;white-space:pre-wrap;overflow-wrap:anywhere;margin:0';
    details.textContent = message;
    surface.append(heading, actions, details);
    target.replaceChildren(surface);
  }
}

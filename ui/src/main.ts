import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';

const target = document.getElementById('app');
if (target) {
  try {
    mount(App, { target });
  } catch (err) {
    const message = err instanceof Error ? err.stack || err.message : String(err);
    target.innerHTML = `<div style="padding:24px;font-family:-apple-system,system-ui,sans-serif;color:#18181b;background:#ffffff;height:100vh;"><h2 style="margin:0 0 8px;font-size:16px;">wzyrm failed to start</h2><pre style="font-size:12px;color:#52525b;white-space:pre-wrap;">${message.replace(/[&<>]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' }[c] || c))}</pre></div>`;
  }
}

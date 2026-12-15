import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';

document.documentElement.style.removeProperty('background-color');
const target = document.getElementById('app');
if (target) {
  try {
    mount(App, { target });
  } catch (err) {
    const message = err instanceof Error ? err.stack || err.message : String(err);
    const surface = document.createElement('div');
    surface.style.cssText = 'padding:24px;font-family:var(--font-sans,-apple-system,system-ui,sans-serif);color:var(--ink-primary,#18181b);background:var(--bg-canvas,#fff);height:100vh;overflow:auto';
    const heading = document.createElement('h2');
    heading.style.cssText = 'margin:0 0 8px;font-size:16px';
    heading.textContent = 'wzyrm failed to start';
    const details = document.createElement('pre');
    details.style.cssText = 'font:12px var(--font-mono,ui-monospace,monospace);color:var(--ink-secondary,#52525b);white-space:pre-wrap;overflow-wrap:anywhere';
    details.textContent = message;
    surface.append(heading, details);
    target.replaceChildren(surface);
  }
}

(() => {
  if (typeof window.__wzyrmSnapCleanup === 'function') {
    window.__wzyrmSnapCleanup();
  }

  const config = window.__wzyrmSnapConfig || { channel: null, note: '' };
  delete window.__wzyrmSnapConfig;

  const ext = globalThis.chrome ?? globalThis.browser;
  const host = document.createElement('div');
  host.setAttribute('data-wzyrm-snap-host', '1');
  host.style.cssText = 'all:initial;position:fixed;inset:0;pointer-events:none;z-index:2147483647;';
  const shadow = host.attachShadow({ mode: 'open' });

  const cursorStyle = document.createElement('style');
  cursorStyle.setAttribute('data-wzyrm-snap-cursor', '1');
  cursorStyle.textContent = 'html, html * { cursor: crosshair !important; }';

  shadow.innerHTML = `
    <style>
      :host { all: initial; }
      * { box-sizing: border-box; font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif; }
      .box {
        position: fixed;
        display: none;
        pointer-events: none;
        border: 2px solid #2b4bf2;
        background: rgba(43, 75, 242, 0.08);
        border-radius: 4px;
        box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.65);
        transition: top 50ms ease-out, left 50ms ease-out, width 50ms ease-out, height 50ms ease-out;
      }
      .dim {
        position: fixed;
        display: none;
        pointer-events: none;
        background: #1f1f23;
        color: #ffffff;
        font-family: ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace;
        font-variant-numeric: tabular-nums;
        font-size: 11px;
        line-height: 1.25;
        padding: 3px 7px;
        border-radius: 5px;
        white-space: nowrap;
        box-shadow: 0 4px 12px rgba(15, 23, 42, 0.22);
      }
      .hud {
        position: fixed;
        top: 14px;
        left: 50%;
        transform: translateX(-50%);
        display: inline-flex;
        align-items: center;
        gap: 8px;
        padding: 7px 12px;
        border-radius: 999px;
        background: #1f1f23;
        color: #ffffff;
        font-size: 12px;
        line-height: 1.2;
        box-shadow: 0 10px 28px rgba(15, 23, 42, 0.26);
        pointer-events: none;
      }
      .hud-channel {
        font-family: ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace;
        font-size: 11px;
        padding: 2px 6px;
        border-radius: 4px;
        background: rgba(255, 255, 255, 0.14);
        color: #ffffff;
      }
      .hud-sep {
        width: 1px;
        height: 12px;
        background: rgba(255, 255, 255, 0.2);
      }
      .hud-muted {
        color: rgba(255, 255, 255, 0.72);
        font-size: 11.5px;
      }
      .toast {
        position: fixed;
        bottom: 18px;
        right: 18px;
        display: none;
        align-items: center;
        gap: 7px;
        padding: 8px 12px;
        border-radius: 8px;
        background: #1f1f23;
        color: #ffffff;
        font-size: 12.5px;
        font-weight: 500;
        box-shadow: 0 10px 28px rgba(15, 23, 42, 0.24);
      }
      .toast.error { background: #dc2626; }
      .dot {
        width: 7px;
        height: 7px;
        border-radius: 999px;
        background: #16a34a;
        flex-shrink: 0;
      }
      .toast.error .dot { background: #ffffff; }
    </style>
    <div class="box" id="box"></div>
    <div class="dim" id="dim"></div>
    <div class="hud" id="hud">
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M6 2v14a2 2 0 0 0 2 2h14"/>
        <path d="M18 22V8a2 2 0 0 0-2-2H2"/>
      </svg>
      <span>Click element to snap</span>
      <span class="hud-channel">${config.channel ? '#' + String(config.channel).replace(/[<>&"]/g, '') : 'Default channel'}</span>
      <span class="hud-sep"></span>
      <span class="hud-muted">Up/Down adjust · Esc cancel</span>
    </div>
    <div class="toast" id="toast"><span class="dot"></span><span id="toast-text"></span></div>
  `;

  const boxEl = shadow.getElementById('box');
  const dimEl = shadow.getElementById('dim');
  const hudEl = shadow.getElementById('hud');
  const toastEl = shadow.getElementById('toast');
  const toastTextEl = shadow.getElementById('toast-text');

  (document.head || document.documentElement).appendChild(cursorStyle);
  document.documentElement.appendChild(host);

  let active = true;
  let activeEl = null;
  let childStack = [];
  let pendingRaf = 0;

  function elementLabel(el) {
    if (!el || el.nodeType !== 1) return '';
    let label = el.tagName.toLowerCase();
    if (el.id) {
      label += `#${el.id.slice(0, 20)}`;
    } else if (typeof el.className === 'string' && el.className.trim()) {
      const firstClass = el.className.trim().split(/\s+/)[0];
      if (firstClass) label += `.${firstClass.slice(0, 20)}`;
    }
    return label;
  }

  function viewportBounds() {
    return {
      width: document.documentElement.clientWidth || window.innerWidth,
      height: document.documentElement.clientHeight || window.innerHeight
    };
  }

  function clampedViewportRect(el) {
    const vp = viewportBounds();
    const r = el.getBoundingClientRect();
    const x = Math.max(0, r.left);
    const y = Math.max(0, r.top);
    const right = Math.min(vp.width, r.right);
    const bottom = Math.min(vp.height, r.bottom);
    return {
      x,
      y,
      width: Math.max(0, right - x),
      height: Math.max(0, bottom - y)
    };
  }

  function renderBox(el) {
    if (!active || !el || !el.isConnected) {
      boxEl.style.display = 'none';
      dimEl.style.display = 'none';
      return;
    }
    const r = clampedViewportRect(el);
    if (r.width < 2 || r.height < 2) {
      boxEl.style.display = 'none';
      dimEl.style.display = 'none';
      return;
    }

    boxEl.style.display = 'block';
    boxEl.style.left = `${r.x}px`;
    boxEl.style.top = `${r.y}px`;
    boxEl.style.width = `${r.width}px`;
    boxEl.style.height = `${r.height}px`;

    dimEl.textContent = `${elementLabel(el)} · ${Math.round(r.width)}x${Math.round(r.height)}`;
    dimEl.style.display = 'block';
    const vp = viewportBounds();
    const dimWidth = dimEl.offsetWidth || 180;
    const dimHeight = dimEl.offsetHeight || 22;
    const dimTop = r.y >= dimHeight + 8
      ? r.y - dimHeight - 6
      : Math.max(6, Math.min(vp.height - dimHeight - 6, r.y + r.height + 6));
    const dimLeft = Math.max(6, Math.min(vp.width - dimWidth - 6, r.x));
    dimEl.style.top = `${dimTop}px`;
    dimEl.style.left = `${dimLeft}px`;
  }

  function pickElementAt(x, y) {
    const stack = document.elementsFromPoint(x, y);
    for (const el of stack) {
      if (el === host || host.contains(el)) continue;
      if (el === document.documentElement) continue;
      return el;
    }
    return null;
  }

  function onMouseMove(e) {
    if (!active) return;
    if (pendingRaf) cancelAnimationFrame(pendingRaf);
    const cx = e.clientX;
    const cy = e.clientY;
    pendingRaf = requestAnimationFrame(() => {
      pendingRaf = 0;
      const el = pickElementAt(cx, cy);
      if (el !== activeEl) {
        activeEl = el;
        childStack = [];
        renderBox(activeEl);
      }
    });
  }

  function onViewportChange() {
    if (!active || !activeEl) return;
    renderBox(activeEl);
  }

  function swallowPointer(e) {
    if (!active) return;
    e.preventDefault();
    e.stopPropagation();
    e.stopImmediatePropagation();
  }

  function detachListeners() {
    active = false;
    if (pendingRaf) {
      cancelAnimationFrame(pendingRaf);
      pendingRaf = 0;
    }
    cursorStyle.remove();
    window.removeEventListener('mousemove', onMouseMove, true);
    window.removeEventListener('pointerdown', swallowPointer, true);
    window.removeEventListener('mousedown', swallowPointer, true);
    window.removeEventListener('mouseup', swallowPointer, true);
    window.removeEventListener('click', onClick, true);
    window.removeEventListener('keydown', onKeyDown, true);
    window.removeEventListener('scroll', onViewportChange, true);
    window.removeEventListener('resize', onViewportChange, true);
  }

  function cleanup() {
    detachListeners();
    host.remove();
    delete window.__wzyrmSnapCleanup;
  }

  function showToast(message, isError = false) {
    toastTextEl.textContent = message;
    toastEl.classList.toggle('error', isError);
    toastEl.style.display = 'inline-flex';
    setTimeout(() => {
      host.remove();
      if (window.__wzyrmSnapCleanup === cleanup) {
        delete window.__wzyrmSnapCleanup;
      }
    }, isError ? 3200 : 2000);
  }

  function waitTwoFrames() {
    return new Promise((resolve) => {
      requestAnimationFrame(() => requestAnimationFrame(resolve));
    });
  }

  async function snapTarget(el) {
    if (!el || !el.isConnected) {
      cleanup();
      return;
    }
    const rect = clampedViewportRect(el);
    const elementHint = elementLabel(el);
    detachListeners();

    // Hide highlight and HUD before validation/capture so chrome never lingers or leaks into PNG.
    boxEl.style.display = 'none';
    dimEl.style.display = 'none';
    hudEl.style.display = 'none';

    if (rect.width < 4 || rect.height < 4) {
      showToast('Selected region is too small', true);
      return;
    }

    await waitTwoFrames();

    try {
      const response = await ext.runtime.sendMessage({
        type: 'wzyrm:snap-capture',
        hubUrl: config.hubUrl,
        rect,
        dpr: window.devicePixelRatio || 1,
        viewport: { width: window.innerWidth, height: window.innerHeight },
        clientViewport: {
          width: document.documentElement.clientWidth || window.innerWidth,
          height: document.documentElement.clientHeight || window.innerHeight
        },
        pageUrl: location.href,
        pageTitle: document.title || '',
        elementHint,
        channel: config.channel,
        channelId: config.channelId,
        note: config.note || ''
      });
      if (response?.ok) {
        showToast(response.channel ? `Snapped to #${response.channel}` : 'Snap saved');
      } else {
        showToast(response?.error || 'Snap upload failed', true);
      }
    } catch (err) {
      showToast(err?.message || 'Snap upload failed', true);
    }
  }

  function onClick(e) {
    if (!active) return;
    e.preventDefault();
    e.stopPropagation();
    e.stopImmediatePropagation();
    // A click can beat the queued hover frame. Preserve explicit keyboard expansion.
    const target = childStack.length && !pendingRaf ? activeEl : pickElementAt(e.clientX, e.clientY);
    void snapTarget(target);
  }

  function onKeyDown(e) {
    if (!active) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      cleanup();
      return;
    }
    if (e.key === 'ArrowUp' && activeEl?.parentElement && activeEl.parentElement !== document.documentElement) {
      e.preventDefault();
      e.stopPropagation();
      childStack.push(activeEl);
      activeEl = activeEl.parentElement;
      renderBox(activeEl);
      return;
    }
    if (e.key === 'ArrowDown' && childStack.length > 0) {
      e.preventDefault();
      e.stopPropagation();
      activeEl = childStack.pop();
      renderBox(activeEl);
      return;
    }
    if (e.key === 'Enter' && activeEl) {
      e.preventDefault();
      e.stopPropagation();
      void snapTarget(activeEl);
    }
  }

  window.__wzyrmSnapCleanup = cleanup;
  window.addEventListener('mousemove', onMouseMove, true);
  window.addEventListener('pointerdown', swallowPointer, true);
  window.addEventListener('mousedown', swallowPointer, true);
  window.addEventListener('mouseup', swallowPointer, true);
  window.addEventListener('click', onClick, true);
  window.addEventListener('keydown', onKeyDown, true);
  window.addEventListener('scroll', onViewportChange, true);
  window.addEventListener('resize', onViewportChange, true);
})();

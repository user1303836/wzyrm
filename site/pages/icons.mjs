const paths = {
  search: '<circle cx="11" cy="11" r="7"/><path d="M20 20l-3.7-3.7"/>',
  download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 3v12"/>',
  menu: '<path d="M4 5h16M4 12h16M4 19h16"/>',
  down: '<path d="m6 9 6 6 6-6"/>',
  previous: '<path d="m15 18-6-6 6-6"/>',
  next: '<path d="m9 6 6 6-6 6"/>',
  external: '<path d="M6 18 18 6M7 6h11v11"/>',
  up: '<path d="M12 20V4m-8 8 8-8 8 8"/>',
  arrow: '<path d="M4 12h16m-8-8 8 8-8 8"/>',
  moon: '<path d="M21 12.8A9 9 0 0 1 11.2 3 9.01 9.01 0 1 0 21 12.8Z"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.4 1.4m11.2 11.2L19 19M5 19l1.4-1.4M17.6 6.4 19 5"/>',
  phone: '<rect x="6" y="2" width="12" height="20" rx="2"/><path d="M11 18h2"/>',
  grip: '<path d="M9 6h.01M15 6h.01M9 12h.01M15 12h.01M9 18h.01M15 18h.01" stroke-width="2.4"/>',
  expand: '<path d="M3 9V3h6m6 0h6v6m0 6v6h-6m-6 0H3v-6"/>',
  filter: '<path d="M3 4h18l-7 8v8l-4-2v-6z"/>',
  copy: '<rect x="8" y="8" width="14" height="14" rx="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
  link: '<path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-1.8 1.8M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l1.8-1.8"/>',
  close: '<path d="m6 6 12 12M6 18 18 6"/>',
  check: '<path d="m4 12 5 5L20 6"/>',
  shelf: '<path d="m12 3 10 5-10 5L2 8ZM2 12l10 5 10-5M2 16l10 5 10-5"/>',
  image: '<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="9" r="1.4"/><path d="m21 15-5-5L6 20"/>',
  pipette: '<path d="m10 7 7 7m-5-5 6-6a2.1 2.1 0 0 1 3 3l-6 6M11 8l-7.5 7.5L3 21l5.5-.5L16 13"/>',
  note: '<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8ZM14 2v6h6M8 12h8M8 16h8M8 8h2"/>',
  music: '<path d="M9 18V5l12-2v13"/><ellipse cx="6" cy="18" rx="3" ry="2.6"/><ellipse cx="18" cy="16" rx="3" ry="2.6"/>',
  play: '<path d="M7 5v14l12-7Z" fill="currentColor"/>',
  pause: '<path d="M8 5v14M16 5v14" stroke-width="3.5"/>',
  cut: '<circle cx="6" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M8 8l12 12M8 16 20 4"/>',
  repeat: '<path d="m16 2 4 4-4 4M3 11V9a3 3 0 0 1 3-3h14M8 22l-4-4 4-4m13-1v2a3 3 0 0 1-3 3H4"/>',
  reset: '<path d="M3 5v6h6M3 11a9 9 0 1 1 2.4 7.3"/>',
  devices: '<path d="M14 16H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2v2M6 20h6m-3-4v4"/><rect x="14" y="8" width="8" height="13" rx="2"/>',
  capture: '<rect x="3" y="3" width="18" height="18" rx="3"/><path d="M12 8v8M8 12h8"/>',
  archive: '<rect x="3" y="4" width="18" height="4" rx="1"/><path d="M5 8v12h14V8M10 12h4"/>',
  shell: '<path d="m4 6 6 6-6 6m8 0h8"/>',
  help: '<circle cx="12" cy="12" r="9"/><path d="M9 9c0-4 6-4 6 0 0 2-3 2-3 4.5M12 17h.01"/>'
};

export function icon(name, size = 16) {
  if (!Object.hasOwn(paths, name)) throw new Error(`Unknown icon: ${name}`);
  return `<svg class="icon ${name}-icon" width="${size}" height="${size}" aria-hidden="true"><use href="#i-${name}"/></svg>`;
}

export function symbols(html) {
  const used = Object.entries(paths).filter(([name]) => html.includes(`href="#i-${name}"`));
  return `<svg width="0" height="0" aria-hidden="true" class="symbols">
    ${used.map(([name, path]) => `<symbol id="i-${name}" viewBox="0 0 24 24">${path}</symbol>`).join('\n    ')}
  </svg>`;
}

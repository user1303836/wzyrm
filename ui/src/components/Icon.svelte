<script lang="ts">
  export type IconName =
    | 'search'
    | 'zoom-in'
    | 'zoom-out'
    | 'more'
    | 'star'
    | 'archive'
    | 'message-square-plus'
    | 'browser-tabs'
    | 'plug'
    | 'settings'
    | 'pin'
    | 'pin-filled'
    | 'layers'
    | 'arena'
    | 'image'
    | 'music'
    | 'waveform'
    | 'midi'
    | 'font'
    | 'mic'
    | 'link'
    | 'file'
    | 'file-text'
    | 'video'
    | 'folder-plus'
    | 'folder-open'
    | 'plus'
    | 'minus'
    | 'filmstrip'
    | 'pipette'
    | 'pencil'
    | 'compare'
    | 'swap'
    | 'hash'
    | 'chevron-right'
    | 'chevron-down'
    | 'chevron-up'
    | 'chevron-left'
    | 'x'
    | 'check'
    | 'copy'
    | 'trash'
    | 'reply'
    | 'download'
    | 'upload'
    | 'play'
    | 'stop'
    | 'pause'
    | 'grip'
    | 'list'
    | 'table'
    | 'grid'
    | 'semantic-grid'
    | 'justified'
    | 'tight'
    | 'comfortable'
    | 'sidebar'
    | 'keyboard'
    | 'globe'
    | 'hard-drive'
    | 'wifi'
    | 'wifi-off'
    | 'external-link'
    | 'tag'
    | 'cpu'
    | 'sun'
    | 'moon'
    | 'monitor'
    | 'refresh'
    | 'menu'
    | 'help'
    | 'server'
    | 'smartphone'
    | 'arrow-right'
    | 'arrow-left'
    | 'clock'
    | 'key'
    | 'check-circle'
    | 'alert-circle'
    | 'inbox'
    | 'crop'
    | 'scissors'
    | 'repeat'
    | 'share'
    | 'book-open'
    | 'bookmark'
    | 'sliders'
    | 'pip'
    | 'arrow-up'
    | 'volume'
    | 'volume-off'
    | 'fullscreen'
    | 'exit-fullscreen'
    | 'app-window'
    | 'filter'
    | 'info'
    | 'calendar'
    | 'qr-code'
    | 'shield'
    | 'laptop'
    | 'merge'
    | 'user'
    | 'users'
    | 'rotate-ccw';

  const minusPath = 'M5 12h14';

  let {
    name,
    size = 16,
    strokeWidth = 1.5,
    class: className = ''
  }: {
    name: IconName;
    size?: number;
    strokeWidth?: number;
    class?: string;
  } = $props();
</script>

<svg
  data-icon={name}
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width={strokeWidth}
  stroke-linecap="round"
  stroke-linejoin="round"
  class={`shrink-0 ${className}`}
  aria-hidden="true"
>
  {#if name === 'search'}
    <circle cx="11" cy="11" r="7" />
    <path d="M20 20l-3.5-3.5" />
  {:else if name === 'minus'}
    <path d={minusPath} />
  {:else if name === 'filmstrip'}
    <rect x="2.5" y="4" width="19" height="16" rx="2" />
    <path d="M3 8h18M3 16h18M7 4v4m0 8v4M17 4v4m0 8v4M12 4v4m0 8v4" />
  {:else if name === 'pipette'}
    <path d="m10 7 7 7m-5-5 6-6a2.1 2.1 0 0 1 3 3l-6 6M11 8l-7.5 7.5L3 21l5.5-.5L16 13" />
  {:else if name === 'pencil'}
    <path d="m3 21 1-5L16.5 3.5a2.83 2.83 0 0 1 4 4L8 20l-5 1Zm11-15 4 4" />
  {:else if name === 'compare'}
    <rect x="2" y="4" width="8" height="16" rx="1.5" />
    <rect x="14" y="4" width="8" height="16" rx="1.5" />
  {:else if name === 'swap'}
    <path d="M3 7h17l-4-4m5 14H4l4 4" />
  {:else if name === 'more'}
    <g fill="currentColor" stroke="none">
      <circle cx="5" cy="12" r="1.7" />
      <circle cx="12" cy="12" r="1.7" />
      <circle cx="19" cy="12" r="1.7" />
    </g>
  {:else if name === 'archive'}
    <rect x="2.5" y="3.5" width="19" height="5" rx="1" />
    <path d="M4.5 8.5V19a1.5 1.5 0 0 0 1.5 1.5h12a1.5 1.5 0 0 0 1.5-1.5V8.5M10 13h4" />
  {:else if name === 'star'}
    <path d="m12 2.5 3 6.1 6.8 1-4.9 4.8 1.2 6.7-6.1-3.2-6.1 3.2 1.2-6.7-4.9-4.8 6.8-1z" />
  {:else if name === 'message-square-plus'}
    <path d="M3 21V5.5A2.5 2.5 0 0 1 5.5 3h13A2.5 2.5 0 0 1 21 5.5v9a2.5 2.5 0 0 1-2.5 2.5H8zM12 6.5v7M8.5 10h7" />
  {:else if name === 'browser-tabs'}
    <rect x="2" y="4" width="20" height="16" rx="2.5" />
    <path d="M2 9h20M10 4v5M16 4v5M12 11.5v6m-3-3 3 3 3-3" />
  {:else if name === 'plug'}
    <path d="M9 2v6m6-6v6M5 8h14M6.5 8v4a5.5 5.5 0 0 0 11 0V8M12 17.5V22" />
  {:else if name === 'settings'}
    <circle cx="12" cy="12" r="3" />
    <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
  {:else if name === 'pin'}
    <path d="M12 17v5" />
    <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
  {:else if name === 'pin-filled'}
    <path d="M12 17v5" />
    <path
      fill="currentColor"
      d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"
    />
  {:else if name === 'arena'}
    <path d="M6 6v12m-5-9 10 6M1 15l10-6M18 6v12m-5-9 10 6m-10 0 10-6" />
  {:else if name === 'layers'}
    <path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z" />
    <path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65" />
    <path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65" />
  {:else if name === 'image'}
    <rect width="18" height="18" x="3" y="3" rx="2" ry="2" />
    <circle cx="9" cy="9" r="2" />
    <path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21" />
  {:else if name === 'music'}
    <path d="M9 18V5l12-2v13" />
    <circle cx="6" cy="18" r="3" />
    <circle cx="18" cy="16" r="3" />
  {:else if name === 'zoom-in' || name === 'zoom-out'}
    <circle cx="10" cy="10" r="7" />
    <path d="m15 15 6 6M7 10h6" />
    {#if name === 'zoom-in'}<path d="M10 7v6" />{/if}
  {:else if name === 'midi'}
    <rect x="2.5" y="4" width="19" height="16" rx="2" />
    <path d="M7.25 4v16M12 4v16M16.75 4v16" />
    <path d="M6 4.5h2.5V13H6zM15.5 4.5H18V13h-2.5z" stroke="none" fill="currentColor" />
  {:else if name === 'font'}
    <path d="m2 19 5-14 5 14M4 14h6m5-3.5a5 5 0 0 1 3-1c2 0 3.5 1 3.5 3V19m0-5.5H18c-2.5 0-4 1.1-4 3s1.6 2.8 3.3 2.8c2 0 3.2-1 4.2-2.4" />
  {:else if name === 'waveform'}
    <path d="M2 10v4m4-8v12m4-15v18m4-13v8m4-11v14m4-9v4" />
  {:else if name === 'mic'}
    <rect x="9" y="2" width="6" height="13" rx="3" />
    <path d="M5 10v2a7 7 0 0 0 14 0v-2M12 19v3" />
  {:else if name === 'link'}
    <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
    <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
  {:else if name === 'file'}
    <path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />
    <path d="M14 2v4a2 2 0 0 0 2 2h4" />
  {:else if name === 'file-text'}
    <path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />
    <path d="M14 2v4a2 2 0 0 0 2 2h4" />
    <path d="M10 9H8" />
    <path d="M16 13H8" />
    <path d="M16 17H8" />
  {:else if name === 'video'}
    <path d="m16 13 5.223 3.482a.5.5 0 0 0 .777-.416V7.87a.5.5 0 0 0-.752-.432L16 10.5" />
    <rect x="2" y="6" width="14" height="12" rx="2" />
  {:else if name === 'folder-plus'}
    <path d="M12 10v6" />
    <path d="M9 13h6" />
    <path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z" />
  {:else if name === 'folder-open'}
    <path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2" />
  {:else if name === 'plus'}
    <path d={minusPath} />
    <path d="M12 5v14" />
  {:else if name === 'hash'}
    <line x1="4" x2="20" y1="9" y2="9" />
    <line x1="4" x2="20" y1="15" y2="15" />
    <line x1="10" x2="8" y1="3" y2="21" />
    <line x1="16" x2="14" y1="3" y2="21" />
  {:else if name === 'chevron-right'}
    <path d="m9 18 6-6-6-6" />
  {:else if name === 'chevron-down'}
    <path d="m6 9 6 6 6-6" />
  {:else if name === 'chevron-up'}
    <path d="m18 15-6-6-6 6" />
  {:else if name === 'chevron-left'}
    <path d="m15 18-6-6 6-6" />
  {:else if name === 'x'}
    <path d="M18 6 6 18" />
    <path d="m6 6 12 12" />
  {:else if name === 'check'}
    <path class="tick" d="M20 6 9 17l-5-5" />
    {#if size === 10 && strokeWidth === 2.4}<path class="partial" display="none" d={minusPath} />{/if}
  {:else if name === 'copy'}
    <rect width="14" height="14" x="8" y="8" rx="2" ry="2" />
    <path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" />
  {:else if name === 'trash'}
    <path d="M3 6h18" />
    <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
    <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
  {:else if name === 'reply'}
    <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
  {:else if name === 'download'}
    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
    <polyline points="7 10 12 15 17 10" />
    <line x1="12" x2="12" y1="15" y2="3" />
  {:else if name === 'upload'}
    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
    <polyline points="17 8 12 3 7 8" />
    <line x1="12" x2="12" y1="3" y2="15" />
  {:else if name === 'play'}
    <polygon points="7 4 21 12 7 20" fill="currentColor" stroke="none" />
  {:else if name === 'stop'}
    <rect x="5" y="5" width="14" height="14" rx="1" fill="currentColor" stroke="none" />
  {:else if name === 'pause'}
    <rect x="6" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none" />
    <rect x="14" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none" />
  {:else if name === 'grip'}
    <g fill="currentColor" stroke="none">
      {#each [6, 12, 18] as y}
        <circle cx="9" cy={y} r={Math.max(1, 15 / size)} />
        <circle cx="15" cy={y} r={Math.max(1, 15 / size)} />
      {/each}
    </g>
  {:else if name === 'list'}
    {#each [6, 12, 18] as y}
      <line x1="8" x2="21" y1={y} y2={y} />
      <circle cx="3" cy={y} r={Math.max(1, 15 / size)} fill="currentColor" stroke="none" />
    {/each}
  {:else if name === 'table'}
    <rect width="18" height="18" x="3" y="3" rx="2" />
    <path d="M3 9h18M3 15h18M14 3v18" />
  {:else if name === 'justified'}
    <rect width="11" height="7" x="2" y="3" rx="1" />
    <rect width="6" height="7" x="16" y="3" rx="1" />
    <rect width="6" height="7" x="2" y="14" rx="1" />
    <rect width="11" height="7" x="11" y="14" rx="1" />
  {:else if name === 'tight'}
    <rect width="5" height="16" x="2" y="4" rx="1" />
    <rect width="5" height="16" x="9.5" y="4" rx="1" />
    <rect width="5" height="16" x="17" y="4" rx="1" />
  {:else if name === 'comfortable'}
    <rect width="6" height="16" x="2" y="4" rx="1" />
    <rect width="6" height="16" x="16" y="4" rx="1" />
  {:else if name === 'semantic-grid'}
    <rect x="3" y="3" width="8" height="6" rx="1" />
    <rect x="14" y="3" width="7" height="10" rx="1" />
    <rect x="3" y="12" width="8" height="9" rx="1" />
    <rect x="14" y="16" width="7" height="5" rx="1" />
  {:else if name === 'grid'}
    <rect width="7" height="7" x="3" y="3" rx="1" />
    <rect width="7" height="7" x="14" y="3" rx="1" />
    <rect width="7" height="7" x="14" y="14" rx="1" />
    <rect width="7" height="7" x="3" y="14" rx="1" />
  {:else if name === 'sidebar'}
    <rect width="18" height="18" x="3" y="3" rx="2" />
    <path d="M9 3v18" />
  {:else if name === 'keyboard'}
    <rect width="20" height="16" x="2" y="4" rx="2" />
    <path d="M6 8h.001" />
    <path d="M10 8h.001" />
    <path d="M14 8h.001" />
    <path d="M18 8h.001" />
    <path d="M8 12h.001" />
    <path d="M12 12h.001" />
    <path d="M16 12h.001" />
    <path d="M7 16h10" />
  {:else if name === 'globe'}
    <circle cx="12" cy="12" r="10" />
    <path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20" />
    <path d="M2 12h20" />
  {:else if name === 'hard-drive'}
    <line x1="22" x2="2" y1="12" y2="12" />
    <path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z" />
    <line x1="6" x2="6.01" y1="16" y2="16" />
    <line x1="10" x2="10.01" y1="16" y2="16" />
  {:else if name === 'wifi'}
    <path d="M12 20h.01" />
    <path d="M2 8.82a15 15 0 0 1 20 0" />
    <path d="M5 12.859a10 10 0 0 1 14 0" />
    <path d="M8.5 16.429a5 5 0 0 1 7 0" />
  {:else if name === 'wifi-off'}
    <path d="M12 20h.01" />
    <path d="M8.5 16.429a5 5 0 0 1 7 0" />
    <path d="M5 12.859a10 10 0 0 1 5.17-2.69" />
    <path d="M19 12.859a10 10 0 0 0-2.007-1.523" />
    <path d="M2 8.82a15 15 0 0 1 4.177-2.643" />
    <path d="M22 8.82a15 15 0 0 0-11.288-3.764" />
    <path d="m2 2 20 20" />
  {:else if name === 'external-link'}
    <path d="M15 3h6v6" />
    <path d="M10 14 21 3" />
    <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
  {:else if name === 'tag'}
    <path d="M12.586 2.586A2 2 0 0 0 11.172 2H4a2 2 0 0 0-2 2v7.172a2 2 0 0 0 .586 1.414l8.704 8.704a2.426 2.426 0 0 0 3.42 0l6.58-6.58a2.426 2.426 0 0 0 0-3.42z" />
    <circle cx="7.5" cy="7.5" r=".5" fill="currentColor" />
  {:else if name === 'cpu'}
    <rect width="16" height="16" x="4" y="4" rx="2" />
    <rect width="6" height="6" x="9" y="9" rx="1" />
    <path d="M15 2v2" />
    <path d="M15 20v2" />
    <path d="M2 15h2" />
    <path d="M2 9h2" />
    <path d="M20 15h2" />
    <path d="M20 9h2" />
    <path d="M9 2v2" />
    <path d="M9 20v2" />
  {:else if name === 'sun'}
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2" />
    <path d="M12 20v2" />
    <path d="m4.93 4.93 1.41 1.41" />
    <path d="m17.66 17.66 1.41 1.41" />
    <path d="M2 12h2" />
    <path d="M20 12h2" />
    <path d="m6.34 17.66-1.41 1.41" />
    <path d="m19.07 4.93-1.41 1.41" />
  {:else if name === 'moon'}
    <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />
  {:else if name === 'monitor'}
    <rect width="20" height="14" x="2" y="3" rx="2" />
    <line x1="8" x2="16" y1="21" y2="21" />
    <line x1="12" x2="12" y1="17" y2="21" />
  {:else if name === 'refresh'}
    <path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8" />
    <path d="M21 3v5h-5" />
    <path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16" />
    <path d="M8 16H3v5" />
  {:else if name === 'menu'}
    <line x1="4" x2="20" y1="12" y2="12" />
    <line x1="4" x2="20" y1="6" y2="6" />
    <line x1="4" x2="20" y1="18" y2="18" />
  {:else if name === 'help'}
    <circle cx="12" cy="12" r="10" />
    <path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3" />
    <path d="M12 17h.01" />
  {:else if name === 'server'}
    <rect width="20" height="8" x="2" y="2" rx="2" ry="2" />
    <rect width="20" height="8" x="2" y="14" rx="2" ry="2" />
    <line x1="6" x2="6.01" y1="6" y2="6" />
    <line x1="6" x2="6.01" y1="18" y2="18" />
  {:else if name === 'smartphone'}
    <rect width="14" height="20" x="5" y="2" rx="2" ry="2" />
    <path d="M12 18h.01" />
  {:else if name === 'arrow-right'}
    <path d={minusPath} />
    <path d="m12 5 7 7-7 7" />
  {:else if name === 'arrow-left'}
    <path d="M19 12H5" />
    <path d="m12 19-7-7 7-7" />
  {:else if name === 'clock'}
    <circle cx="12" cy="12" r="10" />
    <polyline points="12 6 12 12 16 14" />
  {:else if name === 'key'}
    <path d="m15.5 7.5 2.3 2.3a1 1 0 0 0 1.4 0l2.1-2.1a1 1 0 0 0 0-1.4L19 4" />
    <path d="m21 2-9.6 9.6" />
    <circle cx="7.5" cy="15.5" r="5.5" />
  {:else if name === 'check-circle'}
    <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
    <path d="m9 11 3 3L22 4" />
  {:else if name === 'alert-circle'}
    <circle cx="12" cy="12" r="10" />
    <line x1="12" x2="12" y1="8" y2="12" />
    <line x1="12" x2="12.01" y1="16" y2="16" />
  {:else if name === 'inbox'}
    <polyline points="22 12 16 12 14 15 10 15 8 12 2 12" />
    <path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z" />
  {:else if name === 'crop'}
    <path d="M6 3v13a2 2 0 0 0 2 2h13M3 6h13a2 2 0 0 1 2 2v13" />
  {:else if name === 'scissors'}
    <circle cx="6" cy="6" r="3" />
    <circle cx="6" cy="18" r="3" />
    <line x1="20" x2="8.12" y1="4" y2="15.88" />
    <line x1="14.47" x2="20" y1="14.48" y2="20" />
    <line x1="8.12" x2="12" y1="8.12" y2="12" />
  {:else if name === 'repeat'}
    <path d="m17 2 4 4-4 4" />
    <path d="M3 11v-1a4 4 0 0 1 4-4h14" />
    <path d="m7 22-4-4 4-4" />
    <path d="M21 13v1a4 4 0 0 1-4 4H3" />
  {:else if name === 'share'}
    <path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8" />
    <polyline points="16 6 12 2 8 6" />
    <line x1="12" x2="12" y1="2" y2="15" />
  {:else if name === 'book-open'}
    <path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z" />
    <path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z" />
  {:else if name === 'bookmark'}
    <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16z" />
  {:else if name === 'sliders'}
    <line x1="4" x2="4" y1="21" y2="14" />
    <line x1="4" x2="4" y1="10" y2="3" />
    <line x1="12" x2="12" y1="21" y2="12" />
    <line x1="12" x2="12" y1="8" y2="3" />
    <line x1="20" x2="20" y1="21" y2="16" />
    <line x1="20" x2="20" y1="12" y2="3" />
    <line x1="2" x2="6" y1="14" y2="14" />
    <line x1="10" x2="14" y1="8" y2="8" />
    <line x1="18" x2="22" y1="16" y2="16" />
  {:else if name === 'pip'}
    <path d="M21 9V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v10c0 1.1.9 2 2 2h4" />
    <rect width="10" height="7" x="12" y="13" rx="2" />
  {:else if name === 'arrow-up'}
    <path d="m5 12 7-7 7 7" />
    <path d="M12 19V5" />
  {:else if name === 'volume'}
    <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
    <path d="M15.54 8.46a5 5 0 0 1 0 7.07" />
    <path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
  {:else if name === 'volume-off'}
    <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
    <path d="m16 9 6 6m0-6-6 6" />
  {:else if name === 'fullscreen'}
    <path d="M3 9V4h5m8 0h5v5m0 6v5h-5m-8 0H3v-5" />
  {:else if name === 'exit-fullscreen'}
    <path d="M8 4v5H3m18 0h-5V4m0 16v-5h5M3 15h5v5" />
  {:else if name === 'app-window'}
    <rect x="2" y="4" width="20" height="16" rx="2" />
    <path d="M2 9h20" />
    <path d="M6 6.5h.01" />
    <path d="M9.5 6.5h.01" />
  {:else if name === 'filter'}
    <polygon points="22 3 2 3 10 12.46 10 19 14 21 14 12.46 22 3" />
  {:else if name === 'info'}
    <circle cx="12" cy="12" r="10" />
    <path d="M12 16v-4" />
    <path d="M12 8h.01" />
  {:else if name === 'calendar'}
    <rect width="18" height="18" x="3" y="4" rx="2" />
    <line x1="16" x2="16" y1="2" y2="6" />
    <line x1="8" x2="8" y1="2" y2="6" />
    <line x1="3" x2="21" y1="10" y2="10" />
  {:else if name === 'qr-code'}
    <rect width="5" height="5" x="3" y="3" rx="1" />
    <rect width="5" height="5" x="16" y="3" rx="1" />
    <rect width="5" height="5" x="3" y="16" rx="1" />
    <path d="M21 16h-3a2 2 0 0 0-2 2v3" />
    <path d="M21 21v.01" />
    <path d="M12 7v3a2 2 0 0 1-2 2H7" />
    <path d="M3 12h.01" />
    <path d="M12 3h.01" />
    <path d="M12 16v.01" />
    <path d="M16 12h1" />
    <path d="M21 12v.01" />
    <path d="M12 21v-1" />
  {:else if name === 'shield'}
    <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
  {:else if name === 'laptop'}
    <path d="M20 16V7a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v9m16 0H4m16 0 1.28 2.55a1 1 0 0 1-.9 1.45H3.62a1 1 0 0 1-.9-1.45L4 16" />
  {:else if name === 'merge'}
    <path d="m8 6 4-4 4 4" />
    <path d="M12 2v10.3a4 4 0 0 1-1.172 2.872L4 22" />
    <path d="m20 22-5-5" />
  {:else if name === 'user'}
    <path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2" />
    <circle cx="12" cy="7" r="4" />
  {:else if name === 'users'}
    <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
    <circle cx="9" cy="7" r="4" />
    <path d="M22 21v-2a4 4 0 0 0-3-3.87" />
    <path d="M16 3.13a4 4 0 0 1 0 7.75" />
  {:else if name === 'rotate-ccw'}
    <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
    <path d="M3 3v5h5" />
  {/if}
</svg>

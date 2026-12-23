function searchPreview(hit, helpers) {
  if (!hit) return ''
  const { item: o, file: f, channel } = hit
  if (channel) return `<p class="channel-preview">${helpers.symbols.icon(channel)}${safe(channel)}</p>`
  let asset = ''
  if (f) {
    const i = o.files.indexOf(f)
    const meta = [f.mime, f.dimensions?.join(' × '), f.duration && fmt(f.duration), sizeOf(f.size)]
    const strip =
      o.files.length > 1
        ? `<div class="filmstrip" role="group" aria-label="Attachments">
      ${o.files
        .map(
          (
            file,
            j,
          ) => `<button aria-pressed="${file === f}" data-preview-index="${j}" data-file="${j}" draggable="true" aria-label="Select ${safe(file.name)}" title="${safe(file.name)}">
        ${file.preview || file.type === 'image' ? `<img alt="" draggable="false" src="${file.preview || file.src}">` : icon(file.type === 'audio' ? 'AudioLines' : 'File')}
      </button>`,
        )
        .join('')}</div>`
        : ''
    asset = `<div data-file="${i}" class="found-asset">
      ${helpers.photo(f, i) || helpers.fileHTML(f, i)}
      <div class="found-caption" draggable="true"><strong>${safe(f.name)}</strong>
      <small>${meta.filter(Boolean).map(safe).join(' · ')}</small></div>
      </div>${strip}`
  }
  return `<article data-id="${o.id}">${asset}${linkPreview(o.text) || (o.text ? `<p>${helpers.format(o.text)}</p>` : '')}
    ${o.tabs ? `<button data-act="inspectTabs" class="slim-act">${icon('PanelsTopLeft')} ${o.tabs.length} tabs</button>` : ''}
    <small class="found-source">${helpers.symbols.icon(o.channel, 13)}${safe(o.channel)} · ${safe(longTime(o.created))}</small>
  </article>`
}

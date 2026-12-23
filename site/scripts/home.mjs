import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import { basename, extname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { Script } from 'node:vm'
import { icons } from '../public/vendor/lucide.mjs'
import { fallback, fileSize } from '../public/assets/releases.js'
import { commandHTML, macInstallCommand, macScriptSource, siteHeader } from '../pages/layout.mjs'
import { symbolStyles } from './symbols.mjs'

const base = fileURLToPath(new URL('../pages/home/', import.meta.url))
const read = (name) => readFileSync(join(base, name), 'utf8')
const ten = { credit: 'audio by ten', artistPage: 'http://soundcloud.com/vwxi' }
const artists = {
  'Thank God the Lordy!🕊️ [ROCK3T🚀T3CHNO].mp3': ten,
  'ttw.mp3': ten,
  'Hydration Screen.mp3': ten,
  'qoeur.mp3': ten,
  'Grace Under Maximal Pressure.mp3': { credit: 'Audio by binty' },
}
const playlist = Object.keys(artists)

function download(id, platform, format) {
  const { url, size } = fallback.assets[id]
  return `<a data-asset="${id}" href="${url}" target="_blank" rel="noreferrer">
      <span>${platform}</span><span>${format}</span><span data-size="${id}">${fileSize(size)}</span>
      <i data-lucide="download"></i>
    </a>`
}

function library(asset) {
  const sizes = JSON.parse(read('previews/sizes.json'))
  const originals = JSON.parse(read('previews/originals.json'))
  const files = {}
  for (const [name, meta] of Object.entries(originals)) {
    if (basename(name) !== name || !/\.(jpe?g|png|webp|mp3|mp4)$/i.test(name))
      throw Error('Invalid attachment ' + name)
    const candidates = ['media', 'chamber']
      .map((folder) => join(base, folder, name))
      .filter((path) => existsSync(path))
    if (candidates.length !== 1) throw Error('Missing or duplicate attachment ' + name)
    const bytes = readFileSync(candidates[0])
    const poster = join(base, 'previews', name + '.jpg')
    files[name] = {
      name,
      size: bytes.length,
      ...meta,
      ...artists[name],
      src: asset(extname(name), bytes),
      ...(existsSync(poster) && { preview: asset('.jpg', readFileSync(poster)), posterSize: sizes[name] }),
    }
  }
  for (const key of playlist)
    if (!files[key]?.peaks?.length) throw Error('Missing waveform for ' + key + '. Run npm run previews.')
  const clip = {
    id: 'mr7rjlVOqfY',
    url: 'https://youtu.be/mr7rjlVOqfY',
    title: 'hearts away - homework Www.RiverBank.Mov',
    creator: 'iceepilot',
    poster: asset('.jpg', readFileSync(join(base, 'previews/mr7rjlVOqfY.jpg'))),
  }
  const linkImages = Object.fromEntries(
    ['flip', 'deepseek', 'kache-avatar', 'flip-avatar'].map((name) => [
      name,
      asset('.jpg', readFileSync(join(base, 'previews', name + '.jpg'))),
    ]),
  )
  return { files, release: fallback, playlist, clip, linkImages }
}

export function sharedScripts() {
  return ['voiceMemo', 'lightboxPeek', 'symbols', 'semanticGrid', 'sidebar', 'contactSheet'].map((name) => {
    const code = stripTypeScriptTypes(read('../../../ui/src/lib/' + name + '.ts'))
      .replace(/^export (?=(?:async )?function\b|class\b|const\b)/gm, '')
      .replace(/^export \{ isEditableTarget \} from .*$/m, '')
    if (name === 'symbols')
      return `const symbolCatalog = (() => {
      ${code}
      return { ROW_TINTS, SYMBOL_CATEGORIES, DEFAULT_CHANNEL_SYMBOL_ID, filterSymbols, getSymbol }
    })()`
    if (name === 'sidebar')
      return `const sidebarSizing = (() => {
      ${code}
      return { sidebarWidth, clampSidebarWidth, trackSidebarResize }
    })()`
    if (name === 'semanticGrid')
      return `const semanticGrid = (() => {
      ${code}
      return { computeGridMetrics, cellRect, computeTerritoryGeometry, computeIslandLabels, islandLabelOpacity,
        computeAffinityArcs, fitCamera, formatZoomMultiplier, clampCamera, panCamera, zoomAroundPoint,
        fitTopicCamera, focusCellCamera, findNeighborCell, generateMiniWaveform }
    })()`
    if (name !== 'contactSheet') return code
    return `const contactSheet = (() => {
      ${code}
      return { sheetPreferences, layoutDays, moveInSheet, sheetAnchor, dayHeaderHeight, minSize, maxSize }
    })()`
  })
}

function scripts() {
  const scripts = [
    'core.js',
    'rotor.js',
    'pearl.js',
    'wave.js',
    'dissection.js',
    'mark.js',
    'chamber.js',
    'specimens.js',
    'outside.js',
    'retina.js',
    'metallurgy.js',
    'orbit.js',
    'rooms.js',
    'workshop.js',
    'passages.js',
    'tabs.js',
    'workspace.js',
    'capture.js',
    'capture-tools.js',
    'find-preview.js',
    'library.js',
    'contact.js',
    'selection.js',
    'links.js',
    'symbols.js',
    'semantic.js',
    'sidebar.js',
    'replica.js',
    'scene.js',
    'anatomy.js',
    'projection.js',
    'zone.js',
  ].map(read)
  return "'use strict';\n" + [read('tab-data.js'), ...sharedScripts(), ...scripts].join('\n;\n')
}

export function home(dir) {
  mkdirSync(join(dir, 'media'), { recursive: true })
  function asset(ext, data) {
    const hash = createHash('sha256').update(data).digest('hex').slice(0, 24)
    const path = 'media/' + hash + ext
    if (ext === '.js') new Script(data, { filename: path })
    writeFileSync(join(dir, path), data)
    return '/' + path
  }
  let html = read('../home.html')
  function inject(what, content) {
    const mark = '<!--' + what + '-->'
    if (!html.includes(mark)) throw Error('Missing ' + what)
    html = html.replaceAll(mark, () => content)
  }
  inject('anatomy', read('anatomy.html'))
  inject('siteHeader', siteHeader('home'))
  inject('infoHead', siteHeader('info'))
  inject('zone', read('zone.html'))
  inject('mac-command', commandHTML(macInstallCommand))
  inject('mac-source', macScriptSource)
  inject('download-version', fallback.tag)
  inject(
    'other-downloads',
    [
      download('windows', 'Windows', 'x64'),
      download('linux', 'Linux', 'AppImage'),
      download('deb', 'Linux', 'Debian'),
      download('android', 'Android', 'APK'),
      download('extension', 'Browser', 'Extension'),
    ].join('\n    '),
  )
  const styles = [
    'page',
    'anatomy',
    'zone',
    'window',
    'replica',
    'tabs',
    'workspace',
    'library',
    'links',
    'symbols',
    'semantic',
  ].map((name) => read(name + '.css'))
  styles.push(symbolStyles())
  const molt = asset('.webp', readFileSync(join(base, 'molt.webp')))
  styles.push(':root{--still:url(/assets/crest.webp);--unwound:url(' + molt + ')}')
  styles.unshift(read('../../public/assets/base.css'))
  inject('styles', styles.join('\n'))
  const symbolNames = new Set(
    'Image Video Music FileText Mic Upload ChevronDown ChevronUp Repeat Archive ArrowUpRight Plus Tag MonitorSmartphone CheckSquare List Filter Ellipsis FolderOpen Calendar CalendarDays CopyPlus CircleCheck ArrowDown ArrowLeft ArrowRight ArrowUp Trash2 ListFilter ChevronsUpDown Square Library AudioLines Star ChevronLeft ChevronRight Check Clock Copy Download ExternalLink File Files Hash Images Info Laptop Layers Link Link2 Moon Pause Pin PinOff Play RotateCcw Search StickyNote Sun Trash2 X'.split(
      ' ',
    ),
  )
  for (const name of ['Pipette', 'Minus', 'Bookmark', 'GripVertical', 'Globe', 'Monitor'])
    symbolNames.add(name)
  html = html.replaceAll(/<i data-lucide="([\w-]+)"><\/i>/g, (_, name) => {
    name = name
      .split('-')
      .map((part) => part[0].toUpperCase() + part.slice(1))
      .join('')
    symbolNames.add(name)
    return '<svg class="lucide" aria-hidden="true"><use href="#i' + name + '"></use></svg>'
  })
  const sourceIcons = read('../../../ui/src/components/Icon.svelte')
  const sheetIcons = new Set(['Justified', 'Tight', 'Comfortable'])
  const symbols = [...symbolNames]
    .map((name) => {
      if (sheetIcons.has(name)) {
        const start = `{:else if name === '${name.toLowerCase()}'}`
        const body = sourceIcons.split(start)[1]?.split('{:else')[0]
        if (!body) throw Error('Missing grid icon: ' + name)
        return `<symbol viewBox="0 0 24 24" id="i${name}">${body}</symbol>`
      }
      const children = icons[name]
      if (!children) throw Error('Missing symbol ' + name)
      return (
        '<symbol viewBox="0 0 24 24" id="i' +
        name +
        '">' +
        children
          .map(
            ([tag, attrs]) =>
              '<' +
              tag +
              ' ' +
              Object.entries(attrs)
                .map(([k, v]) => k + '="' + v + '"')
                .join(' ') +
              '/>',
          )
          .join('') +
        '</symbol>'
      )
    })
    .join('')
  inject('symbols', symbols)
  inject('data', JSON.stringify(library(asset)).replaceAll('<', '\\u003c'))
  inject('engine', asset('.js', read('vendor.js')))
  inject('js', asset('.js', scripts()))
  return html
}

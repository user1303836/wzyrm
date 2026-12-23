replica = (() => {
  const frame = $('app-win'),
    side = $('app-side'),
    bezel = $('app-bezel'),
    feed = $('pane-scroll')
  const composer = $('composer-input'),
    destination = $('composer-chan')
  const veil = $('overlay'),
    dialog = $('panel')
  const drawer = $('workspaceDrawer'),
    popup = $('popup')
  let pane,
    drawerTrigger,
    quietReturn,
    quietTimer,
    collapsed = false,
    queryScope
  let lastPin = 0,
    activeAttachment,
    dayFilter = '',
    deviceFilter = '',
    typeFilter = 'all'
  const modes = new Map()
  const signal = new AbortController()
  const on = (el, type, fn, opts) => el.addEventListener(type, fn, { ...opts, signal: signal.signal })
  const symbols = channelSymbols({
    frame,
    on,
    popup,
    pop,
    closePopup,
    channels: () => channels,
    change: () => {
      $('clearDemo').hidden = false
    },
  })
  const sideSize = resizeSidebar({ frame, side, on })
  const drawers = workspaceDrawer({ button, photo, fileHTML, saveLink, format, symbols })
  const picked = new Set()
  const selection = workspaceSelection({
    frame,
    feed,
    on,
    picked,
    files: () => (inLibrary() ? library.rows.map((r) => r.f) : visible().flatMap((o) => o.files)),
    posts: () => items,
    entryFor: (f) => entryFor(f),
    lookup: (id) => lookup(id),
    button,
    say,
    jump: showEntry,
    rerender: () => {
      render()
      if (pane?.kind === 'inspector') drawPane(true)
    },
    openFile(o, f) {
      if (f.type === 'video') {
        showEntry(o, f)
        playInline(rowFor(o.id).querySelector('.photo[data-file="' + o.files.indexOf(f) + '"]'), f)
      } else if (visual(f)) seeFile(f, galleryFor(o))
      else info(o, f)
    },
    copyText,
    change: () => {
      $('clearDemo').hidden = false
    },
    layout: () => (inLibrary() ? 'list' : layout),
  })
  const { check, refresh: refreshSelection, toggle: toggleFile, toggleAll, clear: clearSelection } = selection

  const defaults = ['general', 'sound', 'references', 'notes']
  const lenses = {
    everything: 'Everything',
    devices: 'From devices',
    media: 'Media',
    links: 'Links',
    files: 'Files',
    audio: 'Audio',
    pinned: 'Pinned',
  }
  const art = artworks
  const tabTitle = (n) => n + (n === 1 ? ' tab' : ' tabs') + ' saved from Research Window'
  const dump = browserWindow({
    modal,
    frame,
    on,
    toggleSide,
    markDrop,
    say,
    channels: () => channels,
    defaultChannel: () => (which.startsWith('#') ? which.slice(1) : destination.value || 'general'),
    enter(o) {
      close()
      if (quiet) toggleQuiet()
      closeDrawer(false)
      sidebar(false)
      clearSelection()
      select(o)
    },
    leave(o, restore) {
      sidebar(false)
      if (restore) safeFocus(rowFor(o.id)?.querySelector('.tab-bundle') || rowFor(o.id) || feed)
    },
    save(tabs, to, previous) {
      const entry =
        previous?.channel === to ? previous : add(to, 'Today', '', 'Chrome', '', [], false, false, true)
      entry.tabs = tabs
      entry.time = stamp()
      entry.created = Date.now()
      entry.text = tabTitle(tabs.length)
      items = [entry, ...items.filter((o) => o !== entry)]
      $('clearDemo').hidden = false
      go(channel(entry.channel), 'stream')
      return rowFor(entry.id).querySelector('.tab-bundle')
    },
    extract(o, tabs, to) {
      const previous = o.tabs,
        note = o.text
      const moved = tabs.map((t) =>
        add(to, 'Today', stamp(), 'Chrome', t.title + '\nhttps://' + t.host + '/', [], false, false, true),
      )
      o.tabs = previous.filter((t) => !tabs.includes(t))
      if (note === tabTitle(previous.length)) o.text = tabTitle(o.tabs.length)
      items.unshift(...moved)
      render()
      say(moved.length + (moved.length === 1 ? ' tab' : ' tabs') + ' to ' + to, 'Undo', () => {
        if (!items.includes(o)) return
        items = items.filter((it) => !moved.includes(it))
        o.tabs = previous
        o.text = note
        render()
        if (dump.active === o) dump.refresh()
      })
    },
  })
  let items,
    channels,
    which,
    layout,
    active,
    serial = 0,
    quiet = false,
    narrow = false,
    savedFocus
  let messageTimer = 0,
    found = [],
    focused = -1,
    dragLevel = 0
  const channel = (title) => '#' + title
  const composerChannel = () => (which.startsWith('#') ? which.slice(1) : 'general')
  const serialise = (entry) =>
    [
      entry.text,
      linkSearch(entry.text),
      entry.text === book.clip.url ? book.clip.title + ' ' + book.clip.creator + ' youtube' : '',
      entry.channel,
      entry.device,
      ...tagsOf(entry),
      ...entry.files.flatMap((x) => [x.name, x.credit]),
      ...(entry.tabs || []).map((t) => t.title + ' ' + t.host + ' ' + t.cat + (t.kept ? ' kept' : '')),
    ]
      .join(' ')
      .toLowerCase()
  const hyperlinks = (text) =>
    Array.from(text.matchAll(/https?:\/\/[^\s<>"']+/gi), (m) => m[0].replace(/[.,!?;]+$/, ''))
  const visual = (f) => f.type === 'image' || f.type === 'video'
  const entries = (view, apply = false) =>
    items.filter((o) => {
      if (apply && dayFilter && !dateMatches(o, dayFilter)) return false
      if (apply && !matchesFilter(o)) return false
      if (view === 'devices') return !deviceFilter || o.device === deviceFilter
      if (view.startsWith('#')) return channel(o.channel) === view
      if (view.startsWith('!')) return tagsOf(o).some((t) => t.toLowerCase() === view.slice(1).toLowerCase())
      if (view === 'media') return o.files.some(visual)
      if (view === 'audio') return o.files.some((f) => f.type === 'audio')
      if (view === 'links') return !!o.tabs || hyperlinks(o.text).length > 0
      if (view === 'files') return o.files.length > 0
      if (view === 'pinned') return o.pinned
      return true
    })
  const visible = () => entries(which, true)
  const inLibrary = () => layout === 'list' || which === 'audio'
  const toolbarItem = () =>
    inLibrary()
      ? (
          library.rows.find((r) => r.o.id === active && (!activeAttachment || r.f === activeAttachment)) ||
          library.rows[0]
        )?.o
      : visible().find((o) => o.id === active) || entryFor([...picked][0]) || visible()[0]
  const relevant = (o, f) => (o?.files.includes(f) ? f : o?.files[0])
  const isStream = () => layout === 'stream' && !['devices', 'audio'].includes(which)
  const channelPins = () =>
    entries(which)
      .filter((o) => o.pinned)
      .sort((a, b) => b.pinOrder - a.pinOrder || b.created - a.created)
  const modalLayers =
    '.app-side,#sidebarResize,.app-center,#tabWorkspace,.app-rail,.app-status,.workspace-drawer,#exitQuiet'
  const isEditing = (el) => el.matches('input,textarea,select,[contenteditable=true]')
  const safeFocus = (el) => el?.focus({ preventScroll: true })
  const inView = (el, parent) => {
    const box = el.getBoundingClientRect(),
      rect = parent.getBoundingClientRect()
    return box.bottom > rect.top && box.top < rect.bottom
  }
  const rowFor = (id, f = activeAttachment) => {
    const q = '.msg[data-id="' + id + '"]'
    const i = f ? lookup(id)?.files.indexOf(f) : -1
    return (i >= 0 && feed.querySelector(q + '[data-file="' + i + '"]')) || feed.querySelector(q)
  }
  let followEnd = false,
    pinnedTop = -1
  const pinEnd = () => {
    if (!followEnd || !isStream()) return
    feed.scrollTop = feed.scrollHeight
    pinnedTop = feed.scrollTop
  }
  const sheet = createSheet({ feed, on, fileAt, lookup: (id) => lookup(id) })
  const semantic = createSemanticGrid({
    feed,
    on,
    select,
    showEntry,
    info,
    selection,
    format,
    fileHTML,
    photo,
    playInline,
    videoLink,
  })
  const keepEnd = new ResizeObserver(() => {
    sheet.resize()
    semantic.resize()
    pinEnd()
  })
  on(
    feed,
    'scroll',
    () => {
      if (atEnd()) {
        followEnd = !feed.querySelector('.embed-body[aria-busy]')
        pinnedTop = feed.scrollTop
      } else if (Math.abs(feed.scrollTop - pinnedTop) > 1) followEnd = false
    },
    { passive: true },
  )
  const atEnd = () => isStream() && feed.scrollHeight - feed.scrollTop - feed.clientHeight < 4
  function anchorFeed(preferActive = false) {
    const latest = atEnd(),
      current = rowFor(active)
    const row =
      preferActive && current && inView(current, feed)
        ? current
        : all('.msg', feed).find((el) => inView(el, feed))
    const id = row?.dataset.id,
      delta = (row?.offsetTop || 0) - feed.scrollTop
    return () => {
      const target = id && rowFor(id)
      if (latest && !preferActive) {
        followEnd = true
        pinEnd()
      } else if (target) feed.scrollTop = target.offsetTop - delta
    }
  }
  function keepPosition(change, preferActive = false) {
    const restore = anchorFeed(preferActive)
    change()
    restore()
  }
  function select(o, file, focus = false) {
    active = o?.id
    activeAttachment = file
    const current = rowFor(active)
    for (const el of all('.msg', feed)) el.classList.toggle('selected', el === current)
    if (focus && o) {
      const row = rowFor(active)
      safeFocus(row)
      row?.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' })
    }
  }
  const lookup = (id) => items.find((o) => o.id === Number(id))
  const media = () => items.flatMap((o) => o.files).filter(visual)
  const entryFor = (file) => items.find((o) => o.files.includes(file))
  const pics = () =>
    items
      .filter((o) => o.mine)
      .flatMap((o) => o.files)
      .filter((f) => f.type === 'image')
      .concat(artworks)
  function say(text, action, run) {
    clearTimeout(messageTimer)
    const toast = $('toast')
    toast.textContent = text
    toast.hidden = false
    if (action) {
      const button = document.createElement('button')
      button.textContent = action
      button.onclick = () => {
        toast.hidden = true
        run()
      }
      toast.append(button)
    }
    messageTimer = setTimeout(
      () => {
        toast.hidden = true
        toast.replaceChildren()
      },
      action ? 5300 : 2050,
    )
  }
  function add(ch, day, time, device, text, files = [], pinned = false, shelf = false, mine = false) {
    return {
      channel: ch,
      day,
      time,
      device,
      text,
      files,
      pinned,
      shelf,
      mine,
      id: ++serial,
      tags: [],
      created: mine ? Date.now() : captureTime(day, time),
      pinOrder: 0,
    }
  }
  function initialise(params) {
    dump.reset()
    sheet.reset()
    semantic.reset()
    modes.clear()
    symbols.reset()
    sideSize.reset()
    channels = defaults.slice()
    const initialChannel = params?.get('channel')
    const initialView = params?.get('view')
    which = Object.hasOwn(lenses, initialView)
      ? initialView
      : channel(defaults.includes(initialChannel) ? initialChannel : 'general')
    const requested = params?.get('layout')
    layout = viewModes().includes(requested) ? requested : defaultMode()
    modes.set(which, layout)
    items = [
      add('notes', 'Today', '10:34 PM', 'Mac mini', previewLinks.kache),
      add('references', 'Today', '10:30 PM', 'Studio', previewLinks.geohot),
      add('sound', 'Today', '10:25 PM', 'Studio', '', [files['Grace Under Maximal Pressure.mp3']]),
      add('sound', 'Today', '10:24 PM', 'Studio', book.clip.url),
      add('general', 'Today', '10:22 PM', 'Mac mini', 'THE DAWN OF LIQUID SOFTWARE', [
        art[0],
        art[1],
        art[5],
      ]),
      add(
        'general',
        'Today',
        '9:46 PM',
        'Studio',
        'gnna use it or something\n' + samples[0].artistPage,
        [samples[0]],
        true,
      ),
      add('general', 'Today', '9:44 PM', 'Phone', '', [files['stop-trading.png']]),
      add('references', 'Today', '9:42 PM', 'Phone', previewLinks.flip),
      add('references', 'Today', '9:40 PM', 'Phone', '', [files['edges.png']]),
      add(
        'notes',
        'Today',
        '9:31 PM',
        'Phone',
        `Jev makes the decisions, an LLM does the writing, and a little program ties it together.
Jev makes the decisions, an LLM does the writing, and a little program ties it together.
Jev makes the decisions, an LLM does the writing, and a little program ties it together.bro wtf is JEV`,
      ),
      add('sound', 'Today', '9:21 PM', 'Studio', '', [files['the-final-experiment.png']]),
      add('notes', 'Today', '9:14 PM', 'Mac mini', previewLinks.deepseek),
      add('notes', 'Today', '9:06 PM', 'Phone', '', [files['houseplant.png']]),
      add(
        'general',
        'Today',
        '9:03 PM',
        'Mac mini',
        'Swarm riding is how you operate agents. Liquid software inside solid worlds is what you build with them.',
      ),
      add(
        'sound',
        'Today',
        '8:57 PM',
        'Mac mini',
        "since it basically costs absolutely nothing to write software, we're going to make extensions to kumi desktop first class.",
        [files['main_bpatcher_example.png']],
      ),
      add(
        'general',
        'Today',
        '8:45 PM',
        'Phone',
        'She wanted to know where I had bought her. "The Final Fucking Kpop Concert. Ever."',
        [files['ever.png']],
      ),
      add('references', 'Today', '8:43 PM', 'Mac mini', '', [files['swarm-scaling-law.jpg']]),
      add('references', 'Today', '8:41 PM', 'Phone', '', [files['HZUTOBhakAArqKD.jpeg']]),
      add('sound', 'Today', '8:29 PM', 'Phone', '', [files['Screen_Recording_20261216_173316_YouTube.mp4']]),
      add('notes', 'Today', '8:16 PM', 'Mac mini', 'burnign money', [
        files['grimshot-2026-03-03T100828367809175.png'],
      ]),
      add('sound', 'Today', '8:11 PM', 'Phone', '', [files['input-3.png']]),
      add('references', 'Today', '8:08 PM', 'Mac mini', 'https://pubmed.ncbi.nlm.nih.gov/1749828/'),
      add(
        'sound',
        'Today',
        '7:34 PM',
        'Mac mini',
        "think about it because kumi has full read access to your ableton project, so it doesn't necessarily need to modify/write to ableton directly.",
        [files['stab-twirly.png']],
      ),
      add('general', 'Today', '7:13 PM', 'Phone', '', [files['2135418898929561601_1.mp4']]),
      add('general', 'Today', '7:02 PM', 'Mac mini', '', [files['Vnav358Y.mp4']]),
      add('general', 'Today', '6:51 PM', 'Phone', '', [files['gg.webp']]),
      add('general', 'Today', '6:44 PM', 'Phone', '', [files['maquette.png'], files['traffic-cones.png']]),
      add(
        'references',
        'Today',
        '5:41 PM',
        'Mac mini',
        'Square 1:1 sleeve test alongside obsidian violet and acid metal studies. #chrome',
        [art[2]],
        true,
        true,
      ),
      add('notes', 'Today', '5:39 PM', 'Phone', '', [files['just-make-the-computer-better.png']]),
      add('notes', 'Today', '5:06 PM', 'Phone', '', [files['HLW8onDXIAA18XR.jpeg']]),
      add(
        'notes',
        'Today',
        '4:46 PM',
        'Phone',
        `NIC_H — 11/7/26, 9:07 PM
@hunter can you replace those hash tables with a flat array? can we make the pointers an index into the array? can we pack the most commonly used data into upper bits of the index?

@javamonn caching is cope for a slow design. do not add caches and delete all existing caches. instead, redesign it to be faster

@𓉧▟▟▟▟𒓢𝐇AEU𝓜⌬ACOLYTE𒓢▟▟▟▟𓉧 should this be a structure of arrays instead of an array of structures?`,
      ),
      add('references', 'Today', '4:43 PM', 'Phone', '', [files['iterating.png']]),
      add('sound', 'Today', '4:31 PM', 'Phone', '', [files['merch-booth.png']]),
      add('sound', 'Today', '4:09 PM', 'Studio', samples[1].artistPage, [samples[1]]),
      add('notes', 'Today', '3:45 PM', 'Mac mini', '', [files['security-settings.png']]),
      add('references', 'Today', '3:21 PM', 'Studio', '', [files['thru-5.png']]),
      add('notes', 'Today', '3:16 PM', 'Studio', samples[3].artistPage, [samples[3]]),
      add('sound', 'Today', '2:52 PM', 'Studio', 'https://www.youtube.com/watch?v=OrCOflk2QmQ'),
      add('references', 'Today', '2:44 PM', 'Phone', '', [
        files['Screen_Recording_20261208_102934_YouTube.mp4'],
      ]),
      add('sound', 'Today', '2:38 PM', 'Phone', '', [files['eurorack-schudder-1.jpg']]),
      add('references', 'Today', '1:51 PM', 'Phone', '', [files['belllyian-kmlsmira.mp4']]),
      add('notes', 'Today', '1:37 PM', 'Phone', 'D minor in the air conditioning again.'),
      add(
        'general',
        'Yesterday',
        '11:17 PM',
        'Studio',
        'Check the D minor chord voicing. Leave the bus doors in. #field',
      ),
      add('sound', 'Yesterday', '11:14 PM', 'Phone', '', [
        files['Screen_Recording_20260813_121932_YouTube.mp4'],
      ]),
      add('notes', 'Yesterday', '11:02 PM', 'Mac mini', '', [
        files['Screenshot 2026-10-20 at 3.57.26 PM.png'],
      ]),
      add('sound', 'Yesterday', '10:46 PM', 'Phone', '', [files['HZV29sWbYAAGuq6.jpeg']]),
      add('notes', 'Yesterday', '10:28 PM', 'Phone', '', [files['867240h.png']]),
      add('general', 'Yesterday', '9:14 PM', 'Phone', '', [files['84888862.png']]),
      add(
        'general',
        'Yesterday',
        '7:07 PM',
        'Phone',
        'Kinetic silver ribbons crop test. #chrome',
        [art[3]],
        false,
        true,
      ),
      add('sound', 'Yesterday', '5:12 PM', 'Studio', samples[2].artistPage, [samples[2]], true, true),
      add('notes', 'Yesterday', '5:05 PM', 'Mac mini', '', [files['Az6atHJbEKHV7-HM.mp4']]),
      add('references', 'Yesterday', '4:02 PM', 'Phone', '', [files['HECUboQXAAAmUyY.jpeg']]),
      add('references', 'Yesterday', '3:17 PM', 'Mac mini', 'Ceramic cutaway & obsidian refraction plates.', [
        art[4],
        art[6],
      ]),
      add('references', 'Yesterday', '2:41 PM', 'Studio', 'pressure / release', [
        files['suture.jpg'],
        files['burst.jpg'],
      ]),
      add('references', 'Yesterday', '1:18 PM', 'Phone', 'the fruit is looking at me', [
        files['vitriol.jpg'],
        files['pupils.jpg'],
      ]),
      add('references', 'Yesterday', '7:09 AM', 'Studio', '', [files['prism.jpg'], files['gyre.jpg']]),
      add('references', 'Yesterday', '6:40 AM', 'Studio', '', [files['graft.jpg'], files['cistern.jpg']]),
      add('notes', 'Yesterday', '3:37 AM', 'Studio', 'z o n e', [files['zone.png']]),
      add('general', 'Monday', '7:32 PM', 'Phone', '', [files['cirrus.png']]),
      add(
        'references',
        'Monday',
        '6:31 PM',
        'Phone',
        `${previewLinks.zoomer}

Initial reports of a collision between two passenger aircraft, a Delta Airlines CRJ-900 operated by Endeavor Air and an American Airlines A321, on a taxiway at John F. Kennedy International Airport in Queens, New York.`,
      ),
      add(
        'notes',
        'Monday',
        '4:36 PM',
        'Mac mini',
        `🚨🇺🇸 BREAKING:

AN EXPLOSION ROCKED A CHEMICAL PLANT NEAR HOUSTON, and everyone nearby is being told to stay inside!!

The blast and fire hit the LyondellBasell petrochemical plant in Channelview, Texas. Nobody's said yet if anyone got hurt.`,
      ),
      add('general', 'Monday', '3:18 PM', 'Phone', '', [files['HCfFN5CbMAEzPHc.jpeg']]),
      add('general', 'Monday', '9:22 AM', 'Phone', '7th & 7th. No crossing signal. #field'),
    ]
    dayFilter = deviceFilter = ''
    typeFilter = 'all'
    active = activeAttachment = pane = quietReturn = null
    lastPin = 0
    for (const o of items) for (const f of o.files) f.tags = []
    quiet = collapsed = false
    sidebar(false)
    $('exitQuiet').hidden = true
    capture.clear(composerChannel())
    selection.reset()
    $('clearDemo').hidden = true
    render(true)
  }
  function button(action, glyph, title, pressed) {
    return (
      '<button type="button" class="mini-act" data-act="' +
      action +
      '" aria-label="' +
      safe(title) +
      '" title="' +
      safe(title) +
      '"' +
      (pressed == null ? '' : ' aria-pressed="' + pressed + '"') +
      '>' +
      icon(glyph) +
      '</button>'
    )
  }
  function format(text) {
    let out = '',
      pos = 0
    for (const m of text.matchAll(/https?:\/\/[^\s<>"']+|(?<!\S)#[\p{L}\p{N}_-]+/giu)) {
      out += safe(text.slice(pos, m.index))
      const label = m[0]
      if (label[0] === '#')
        out += '<button class="tag" data-tag="' + safe(label) + '">' + safe(label) + '</button>'
      else {
        const url = label.replace(/[.,!?;]+$/, '')
        let valid = false
        try {
          valid = ['https:', 'http:'].includes(new URL(url).protocol)
        } catch {}
        out += valid
          ? '<a href="' +
            safe(url) +
            '" target="_blank" rel="noopener noreferrer">' +
            safe(url) +
            '</a>' +
            safe(label.slice(url.length))
          : safe(label)
      }
      pos = m.index + label.length
    }
    return out + safe(text.slice(pos))
  }
  function saveLink(f) {
    return (
      '<a href="' +
      f.src +
      '" download="' +
      safe(f.name) +
      '" title="Save ' +
      safe(f.name) +
      '" aria-label="Save ' +
      safe(f.name) +
      '">' +
      icon('Download') +
      '</a>'
    )
  }
  function fileHTML(f, i) {
    if (f.type !== 'audio')
      return (
        '<div class="file" data-file="' +
        i +
        '" draggable="true">' +
        icon('File') +
        '<span>' +
        safe(f.name) +
        '</span><small>' +
        sizeOf(f.size) +
        '</small>' +
        saveLink(f) +
        '</div>'
      )
    const credit = !f.credit
      ? ''
      : inLibrary() && f.artistPage
        ? '<a class="audio-credit" href="' +
          safe(f.artistPage) +
          '" target="_blank" rel="noopener noreferrer">' +
          safe(f.credit) +
          '</a>'
        : '<small class="audio-credit">' + safe(f.credit) + '</small>'
    const pts = f.peaks || Array(100).fill(0.07)
    const svg =
      '<svg viewBox="0 0 ' +
      pts.length * 3 +
      ' 40" preserveAspectRatio="none" aria-hidden="true"><path d="' +
      pts
        .map((x, j) => {
          const a = Math.max(1, 19 * x).toFixed(2)
          return 'M' + 3 * j + ' ' + (20 - a) + 'h2v' + 2 * a + 'h-2Z'
        })
        .join('') +
      '"/></svg>'
    return (
      '<div class="recording" data-audio="' +
      f.src +
      '" data-file="' +
      i +
      '"><button class="play" data-track="' +
      safe(f.name) +
      '" data-act="play" type="button" aria-label="Play ' +
      safe(f.name) +
      '">' +
      icon('Play') +
      '</button><div class="rec-centre"><div class="soundmeta"><span draggable="true" title="Drag ' +
      safe(f.name) +
      '">' +
      safe(f.name) +
      '</span><small><time>0:00</time> / <span data-duration>' +
      fmt(f.duration || 0) +
      '</span></small></div><div class="wavelane">' +
      svg +
      svg +
      '<input type="range" min="0" max="1000" aria-label="Seek in ' +
      safe(f.name) +
      '" step="1" data-seek></div>' +
      credit +
      '</div>' +
      saveLink(f) +
      '</div>'
    )
  }
  function photo(file, index) {
    if (!visual(file)) return ''
    const video = file.type === 'video'
    const name = safe(file.name)
    const sizeData = file.posterSize || file.dimensions
    const size = sizeData
      ? ' width="' +
        sizeData[0] +
        '" height="' +
        sizeData[1] +
        '" style="aspect-ratio:' +
        sizeData[0] +
        '/' +
        sizeData[1] +
        '"'
      : ''
    const poster =
      video && !file.preview
        ? '<video muted playsinline preload="metadata" src="' + file.src + '#t=0.01"></video>'
        : '<img draggable="true" alt="' +
          (video ? '' : name) +
          '" src="' +
          (file.preview || file.src) +
          '"' +
          size +
          '>'
    return (
      '<button class="photo' +
      (video ? ' film' : '') +
      '" data-file="' +
      index +
      '" data-act="' +
      file.type +
      '" title="' +
      name +
      '"' +
      (video ? ' aria-label="Play ' + name + '"' : '') +
      '>' +
      poster +
      (video ? icon('Play') : '') +
      '</button>'
    )
  }
  function tile(o, f, i) {
    const visibleTags = (f.tags || []).filter((t) => !postTags(o).includes(t))
    const meta = [f.dimensions?.join('×'), sizeOf(f.size)].filter(Boolean).join(' · ')
    const [w, h] = f.posterSize || f.dimensions || []
    const dimensions = w && h ? ` style="--asset-width:${w}px;--asset-ratio:${w / h}"` : ''
    return `<div class="attachment" data-file="${i}"${dimensions}>${photo(f, i)}${check(f)}<small class="file-label">${safe(meta)}</small>
      ${visibleTags.length ? `<span class="file-tags">${visibleTags.map((t) => `<button data-nav-tag="${safe(t)}">#${safe(t)}</button>`).join('')}</span>` : ''}</div>`
  }
  function gridCells(o) {
    if (!o.files.length && o.text === book.clip.url)
      return `<article class="msg grid-cell grid-clip ${o.id === active ? 'selected' : ''}" tabindex="-1" data-id="${o.id}">${videoLink()}
      <button class="quick-info" data-act="info" title="Inspector" aria-label="Inspect ${safe(book.clip.title)}">${icon('Info')}</button></article>`
    const url = !o.files.length && hyperlinks(o.text).find((url) => linkMetadata.has(url))
    if (url)
      return `<article class="msg grid-cell grid-link" tabindex="-1" data-id="${o.id}">${linkPreview(url)}
        <button class="quick-info" data-act="info" aria-label="Inspect link" title="Inspector">${icon('Info')}</button></article>`
    if (!o.files.length) return message(o)
    return o.files
      .map((f, i) => {
        if (which === 'media' && !visual(f)) return ''
        if (['audio', 'image', 'video', 'file'].includes(typeFilter) && typeFilter !== f.type) return ''
        if (
          which.startsWith('!') &&
          !postTags(o).includes(which.slice(1)) &&
          !(f.tags || []).includes(which.slice(1))
        )
          return ''
        const preview = visual(f)
          ? tile(o, f, i)
          : `<div class="attachment generic" data-file="${i}"><button class="open-grid-file" draggable="true" data-act="info">${icon(f.type === 'audio' ? 'AudioLines' : 'File')}<span>${safe(f.name)}</span></button>${check(f)}</div>`
        return `<article class="msg grid-cell ${o.id === active && f === activeAttachment ? 'selected' : ''}" tabindex="-1" data-id="${o.id}" data-file="${i}">
        ${preview}<button class="quick-info" data-act="info" title="Inspector" aria-label="Inspect ${safe(f.name)}">${icon('Info')}</button>
      </article>`
      })
      .join('')
  }

  function videoLink() {
    const { url, title, creator, poster } = book.clip
    const link = 'href="' + safe(url) + '" target="_blank" rel="noopener noreferrer"'
    return `<div class="video-link">
      <div class="video-player">
        <a class="clip-poster" ${link} aria-label="Play ${safe(title)}">
          <img width="480" height="360" src="${safe(poster)}" alt="">
          <span>${icon('Play')}</span>
        </a>
      </div>
      <a class="clip-title" ${link}>
        <strong>${safe(title)}</strong>
        <span>YouTube · ${safe(creator)} ${icon('ExternalLink')}</span>
      </a>
    </div>`
  }
  function stopEmbed(except) {
    for (const video of all('video[controls]', frame)) {
      if (video !== except && !video.paused) video.pause()
    }
    for (const node of all('.video-player iframe', frame)) {
      node.previousElementSibling.hidden = false
      node.remove()
    }
  }
  function playInline(poster, f) {
    if (!poster) return
    if (poster.matches('video')) {
      if (!poster.paused) return poster.pause()
      poster.play().catch(() => {})
      return
    }
    const video = document.createElement('video')
    video.className = 'photo inline-film'
    video.controls = true
    video.playsInline = true
    video.dataset.file = poster.dataset.file
    video.setAttribute('aria-label', f.name)
    if (f.preview) video.poster = f.preview
    video.src = f.src
    poster.replaceWith(video)
    video.focus({ preventScroll: true })
    video.play().catch((error) => {
      if (!video.isConnected || error.name === 'AbortError' || error.name === 'NotAllowedError') return
      video.replaceWith(poster)
      say('This browser cannot play that clip.')
    })
  }
  on(
    frame,
    'play',
    (e) => {
      if (!e.target.matches('video[controls]')) return
      player.pause()
      stopEmbed(e.target)
    },
    { capture: true },
  )
  on(player, 'play', stopEmbed)
  on($('frameVideo'), 'play', stopEmbed)
  on(window, 'pagehide', stopEmbed)
  for (const panel of [$('info'), $('zone'), $('downloads')]) {
    on(panel, 'toggle', () => {
      if (panel.open) stopEmbed()
    })
  }
  on(feed, 'click', (e) => {
    let poster = e.target.closest('.clip-poster')
    if (!poster || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    // A file URL can't send the origin YouTube requires. Its poster remains a direct watch link.
    if (!/^https?:$/.test(location.protocol)) return
    e.preventDefault()
    player.pause()
    stopEmbed()
    if (poster.closest('.grid-clip')) {
      const o = lookup(poster.closest('[data-id]').dataset.id)
      switchLayout('stream')
      poster = rowFor(o.id).querySelector('.clip-poster')
      poster.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    }
    const iframe = document.createElement('iframe')
    iframe.title = book.clip.title
    iframe.allow = 'autoplay; encrypted-media; picture-in-picture; fullscreen'
    iframe.allowFullscreen = true
    iframe.referrerPolicy = 'strict-origin-when-cross-origin'
    iframe.src = 'https://www.youtube-nocookie.com/embed/' + book.clip.id + '?autoplay=1&playsinline=1&rel=0'
    poster.hidden = true
    poster.after(iframe)
    iframe.focus({ preventScroll: true })
  })
  function messageText(o) {
    if (o.text === book.clip.url) return videoLink()
    const url = hyperlinks(o.text).find((url) => linkMetadata.has(url))
    const text = url ? o.text.replace(url, '').trim() : o.text
    const card = url ? linkPreview(url) : ''
    if (!text) return card
    const body = '<p>' + format(text) + '</p>'
    if (text.length < 260 && text.split('\n').length < 5) return body + card
    return `<div class="post-note" data-embed-expanded="false">${body}
      <div class="embed-actions"><button data-read="note" aria-expanded="false">Show full post${icon('ChevronDown')}</button></div>
    </div>${card}`
  }
  function readAction(btn, o) {
    if (btn.closest('.sheet-grid')) {
      switchLayout('stream')
      btn = rowFor(o.id).querySelector('[data-read]')
      safeFocus(btn)
    }
    const card = btn.closest('.link-card, .post-note')
    const action = btn.dataset.read
    if (action === 'copy') return copyText(card.querySelector('.embed-body').innerText.trim())
    if (feed.contains(card)) followEnd = false
    if (action === 'note') {
      const expanded = btn.getAttribute('aria-expanded') !== 'true'
      card.dataset.embedExpanded = String(expanded)
      btn.setAttribute('aria-expanded', expanded)
      btn.innerHTML = expanded ? 'Collapse' + icon('ChevronUp') : 'Show full post' + icon('ChevronDown')
    } else {
      if (action === 'retry') card.querySelector('.embed-body').hidden = true
      expandPost(card)
    }
    const row = card.closest('.msg')
    if (row && feed.contains(row)) {
      if (card.dataset.embedExpanded === 'true') feed.scrollTop = row.offsetTop - feed.offsetTop - 6
      else row.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' })
    } else card.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' })
  }
  function message(o) {
    const acts =
      button('pin', o.pinned ? 'PinOff' : 'Pin', o.pinned ? 'Unpin' : 'Pin', o.pinned) +
      button(
        'shelve',
        o.shelf ? 'Check' : 'Archive',
        o.shelf ? 'Remove from shelf' : 'Add to shelf',
        o.shelf,
      ) +
      button('info', 'Info', 'Item details')
    const imgs = o.files.map((f, i) => (visual(f) ? tile(o, f, i) : '')).filter(Boolean)
    const grid = imgs.length
      ? '<div class="pictures n' +
        imgs.length +
        ' ' +
        (imgs.length === 1 ? 'solo' : '') +
        '" style="--num:' +
        Math.min(imgs.length, 3) +
        '">' +
        imgs.join('') +
        '</div>'
      : ''
    const other = o.files
      .map((f, i) =>
        visual(f)
          ? ''
          : '<div class="nonvisual" data-file="' + i + '">' + check(f) + fileHTML(f, i) + '</div>',
      )
      .join('')
    const source = which.startsWith('#') ? o.device : channel(o.channel)
    return (
      '<article tabindex="-1" data-id="' +
      o.id +
      '" class="msg' +
      (o.pinned ? ' pinned' : '') +
      (active === o.id ? ' selected' : '') +
      '"><div class="msg-meta"><time title="' +
      safe(longTime(o.created)) +
      '">' +
      safe(o.time) +
      '</time><i class="arrow"></i>' +
      (which.startsWith('#')
        ? '<span class="source">' + safe(source) + '</span>'
        : `<button class="source" data-go="${safe(source)}">${symbols.icon(o.channel, 13)}${safe(o.channel)}</button>`) +
      '<div class="act-group">' +
      acts +
      '</div></div>' +
      messageText(o) +
      (o.tags.length
        ? '<div class="feed-tags">' +
          o.tags
            .map((t) => '<button class="tag" data-nav-tag="' + safe(t) + '">#' + safe(t) + '</button>')
            .join('') +
          '</div>'
        : '') +
      grid +
      (o.tabs ? dump.card(o) : '') +
      other +
      '</article>'
    )
  }
  const empty = (label, ic = 'Layers') => '<div class="blank">' + icon(ic) + safe(label) + '</div>'
  function render(reset = false) {
    const view = visible()
    let html = '',
      last = ''
    if (inLibrary()) html = library.render(view, which === 'audio')
    else if (layout === 'semantic') html = semantic.render(view, which)
    else
      for (const o of isStream() ? view.slice().reverse() : view) {
        if (o.day !== last) {
          last = o.day
          html += '<div class="day-div">' + safe(last) + '</div>'
        }
        html += layout === 'grid' ? gridCells(o) : message(o)
      }
    const nothing = which === 'pinned' ? 'Pin an item to find it here.' : 'Nothing here yet.'
    const restore = reset ? null : anchorFeed()
    feed.innerHTML =
      '<div class="entries' +
      (inLibrary() ? ' library-view' : layout === 'grid' ? ' grid-list sheet-grid' : '') +
      '">' +
      (html || empty(nothing)) +
      '</div>'
    if (!view.some((o) => o.id === active)) active = activeAttachment = null
    if (inLibrary() && !library.rows.some((r) => r.o.id === active && r.f === activeAttachment))
      active = activeAttachment = null
    const count = inLibrary()
      ? library.rows.length
      : layout === 'grid'
        ? all('.msg', feed).length
        : view.length
    const title = lenses[which] || (which.startsWith('!') ? '#' : '') + which.slice(1)
    const glyph = which.startsWith('#') ? symbols.icon(title, 15) : ''
    $('chan-heading').innerHTML = `${glyph}<span title="${safe(title)}">${safe(title)}</span>
      <small id="chan-count" title="${inLibrary() ? 'Matching files' : 'Total posts'}">${count}</small>`
    $('sb-channels').innerHTML = channels
      .map((ch, i) => symbols.row(ch, i, which === channel(ch), entries(channel(ch)).length))
      .join('')
    for (const el of all('[data-view]', frame)) {
      const id = el.dataset.view
      const count = entries(id).length
      el.querySelector('[data-cnt]').textContent = count
      el.setAttribute('aria-pressed', id === which || (id === 'devices' && which.startsWith('@')))
      el.title = el.querySelector('.lens-name').textContent + ' (' + count + ')'
    }
    for (const el of all('[data-layout]', frame)) {
      el.setAttribute('aria-pressed', el.dataset.layout === layout)
      el.title = el.textContent.trim()
      el.setAttribute('aria-label', el.title)
    }
    syncRail()
    if (active) rowFor(active)?.classList.add('selected')
    $('tabCount').textContent = TABS_24.length

    const uniqueFiles = new Set(items.flatMap((o) => o.files))
    let total = 0
    for (const f of uniqueFiles) total += f.size || 0
    $('demoStats').textContent = 'Local · ' + sizeOf(total)
    renderScope()
    sheet.mount()
    semantic.mount()
    refreshSelection()
    if (pane?.kind === 'pinned' || pane?.kind === 'around') drawPane(true)
    if (restore) restore()
    else feed.scrollTop = isStream() ? feed.scrollHeight : 0
    followEnd = atEnd()
    pinnedTop = feed.scrollTop
    keepEnd.disconnect()
    keepEnd.observe(feed)
    keepEnd.observe(feed.firstElementChild)
    paintSound()
  }
  function syncRail() {
    for (const el of all('.app-rail [data-rail]', frame)) {
      const id = el.dataset.rail
      const pressed =
        (id === 'shelf' && selection.open) ||
        id === which ||
        id === pane?.kind ||
        (id === 'date' && (!!dayFilter || popup.dataset.kind === 'date')) ||
        (id === 'quiet' && quiet) ||
        (id === 'tabdump' && detailsOpen && !!dialog.querySelector('.browser-tabs'))
      el.setAttribute('aria-pressed', String(pressed))
      if (id === 'pinned')
        el.dataset.tip = which.startsWith('#')
          ? 'Pinned in ' + which.slice(1) + ' (' + channelPins().length + ')'
          : 'Pinned items'
      el.title = el.dataset.tip
      if (['pinned', 'inspector'].includes(id)) el.setAttribute('aria-controls', 'workspaceDrawer')
    }
  }
  function sidebar(show) {
    const smallSide = narrow || (!!pane && bezel.clientWidth <= 823)
    const floating = smallSide && !!show
    frame.classList.toggle('side-visible', floating)
    sideSize.enable(!smallSide && !collapsed && !quiet)
    $('dismissSidebar').hidden = !floating
    frame.classList.toggle('collapsed', !smallSide && collapsed)
    frame.classList.toggle('quiet', quiet)
    for (const toggle of all('#toggle-sb-btn,#tabsSidebar', frame))
      toggle.setAttribute('aria-expanded', String(smallSide ? floating : !collapsed))
    for (const el of all(modalLayers, frame)) el.inert = detailsOpen || (floating && el !== side)
  }
  function toggleSide() {
    if (quiet) return toggleQuiet()
    if (!narrow && !(pane && bezel.clientWidth <= 823)) collapsed = !collapsed
    const open = !frame.classList.contains('side-visible')
    keepPosition(() => sidebar(open))
    if (frame.classList.contains('side-visible')) safeFocus($('sb-qf-btn'))
  }
  function wakeQuiet() {
    if (!quiet) return
    clearTimeout(quietTimer)
    $('exitQuiet').classList.add('awake')
    quietTimer = setTimeout(() => $('exitQuiet').classList.remove('awake'), 2500)
  }
  function toggleQuiet() {
    tools.preserve()
    keepPosition(() => {
      if (!quiet) {
        quietReturn = { pane, focus: document.activeElement }
        pane = null
        quiet = true
        wakeQuiet()
      } else {
        quiet = false
        clearTimeout(quietTimer)
        pane = quietReturn?.pane || null
      }
      $('exitQuiet').hidden = !quiet
      drawPane()
      sidebar(false)
    })
    if (!quiet) {
      if (quietReturn?.focus?.isConnected) safeFocus(quietReturn.focus)
      quietReturn = null
    }
  }
  $('exitQuiet').onclick = toggleQuiet
  on(frame, 'pointermove', (e) => {
    if (quiet && e.clientY - frame.getBoundingClientRect().top < 64) wakeQuiet()
  })
  let previousWidth = 0
  const resize = new ResizeObserver(() => {
    if (bezel.clientWidth === previousWidth) return
    previousWidth = bezel.clientWidth
    narrow = bezel.clientWidth <= 620
    sidebar(false)
    closePopup()
  })
  resize.observe(bezel)
  function close() {
    stopEmbed()
    tools.preserve()
    closePopup()
    if (!detailsOpen) return false
    detailsOpen = false
    veil.hidden = true
    dialog.innerHTML = ''
    sidebar(false)
    syncRail()
    if (savedFocus?.isConnected) safeFocus(savedFocus)
    savedFocus = null
    return true
  }
  function viewModes() {
    if (which === 'audio') return ['stream']
    return which === 'files' ? ['stream', 'grid', 'list', 'semantic'] : ['stream', 'grid', 'semantic']
  }
  function defaultMode() {
    return modes.get(which) || (which === 'media' ? 'grid' : which === 'files' ? 'list' : 'stream')
  }
  function go(view, mode) {
    dump.back(false)
    closePopup()
    close()
    if (quiet) toggleQuiet()
    if (pane?.kind === 'around' || (pane?.kind === 'pinned' && !view.startsWith('#'))) closeDrawer(false)
    sidebar(false)
    library.reset()
    clearSelection()
    which = view
    layout = mode || defaultMode()
    active = activeAttachment = null
    dayFilter = deviceFilter = ''
    typeFilter = 'all'
    render(true)
    capture.select(composerChannel())
  }
  function switchLayout(mode) {
    if (mode === layout || !viewModes().includes(mode)) return
    modes.set(which, mode)
    const focusedRow = feed.contains(document.activeElement)
    const target = rowFor(active)
    const latest = atEnd()
    const restore = anchorFeed(true)
    const same = target && inView(target, feed)
    if (!same) active = activeAttachment = null
    layout = mode
    render(true)
    if (same || !latest) restore()
    if (same && focusedRow) select(lookup(active), activeAttachment, true)
  }
  function modal(title, body, search = false) {
    tools.preserve()
    closePopup()
    if (!detailsOpen) savedFocus = document.activeElement
    sidebar(false)
    detailsOpen = true
    veil.hidden = false
    for (const el of all(modalLayers, frame)) el.inert = true
    dialog.setAttribute('aria-label', title)
    dialog.innerHTML =
      '<header>' +
      (search
        ? icon('Search') +
          '<input autocomplete="off" type="text" id="query" aria-label="Quick Find" placeholder="Quick Find">'
        : '<h2>' + safe(title) + '</h2>') +
      button('close', 'X', 'Close') +
      '</header><div class="panelBody">' +
      body +
      '</div>'
    const target = dialog.querySelector('input') || dialog
    target.focus({ preventScroll: true })
    syncRail()
  }
  let popupButton
  function closePopup(focus = false) {
    if (popup.hidden) return false
    popup.hidden = true
    popup.removeAttribute('data-kind')
    popup.removeAttribute('style')
    popup.replaceChildren()
    popupButton?.setAttribute('aria-expanded', 'false')
    if (focus) safeFocus(popupButton)
    popupButton = null
    syncRail()
    return true
  }
  function pop(kind, control, content, role = 'menu') {
    closePopup()
    popupButton = control
    popup.dataset.kind = kind
    popupButton?.setAttribute('aria-expanded', 'true')
    popup.setAttribute('role', role)
    popup.setAttribute('aria-label', kind === 'date' ? 'Filter by date' : 'More actions')
    popup.innerHTML = content
    popup.hidden = false
    syncRail()
    safeFocus(popup.querySelector('button') || popup)
  }
  function utilityMenu() {
    if (popup.dataset.kind === 'menu') return closePopup()
    const html = all('.app-rail [data-rail]')
      .map(
        (el) =>
          `<button role="menuitem" data-rail="${el.dataset.rail}">${el.innerHTML}<span>${safe(el.dataset.tip)}</span></button>`,
      )
      .join('')
    pop('menu', $('moreMobile'), html)
  }
  $('moreMobile').onclick = utilityMenu
  on(
    document,
    'pointerdown',
    (e) => {
      if (!popup.hidden && !popup.contains(e.target) && !popupButton?.contains(e.target)) closePopup()
    },
    { capture: true },
  )
  const filters = {
    all: ['All', 'Layers'],
    image: ['Image', 'Image'],
    video: ['Video', 'Video'],
    audio: ['Audio', 'Music'],
    link: ['Link', 'Link'],
    file: ['File', 'File'],
    tabs: ['Dumps', 'PanelsTopLeft'],
    note: ['Note', 'FileText'],
  }
  function matchesFilter(o) {
    if (typeFilter === 'all') return true
    if (typeFilter === 'note') return !!o.text && !o.files.length && !o.tabs
    if (typeFilter === 'link') return !!hyperlinks(o.text).length
    if (typeFilter === 'tabs') return !!o.tabs
    return o.files.some((f) => f.type === typeFilter)
  }
  function applyType(type) {
    closePopup(true)
    typeFilter = type
    active = activeAttachment = null
    render(true)
  }
  const filterButton = $('filterPosts')
  filterButton.onclick = () => {
    if (inLibrary()) return showCalendar(filterButton)
    if (popup.dataset.kind === 'filter') return closePopup(true)
    const choices = Object.entries(filters).filter(
      ([type]) =>
        type === 'all' ||
        (which !== 'media' && which !== 'files') ||
        ['image', 'video'].includes(type) ||
        (which === 'files' && ['audio', 'file'].includes(type)),
    )
    const options = choices
      .map(
        ([type, [label, glyph]]) =>
          `<button data-post-type="${type}" role="menuitemradio" aria-checked="${type === typeFilter}">
        ${icon(glyph)}${label}${type === typeFilter ? icon('Check') : ''}</button>`,
      )
      .join('')
    pop(
      'filter',
      filterButton,
      options + `<button data-act="date" role="menuitem">${icon('Calendar')}Date…</button>`,
    )
    popup.setAttribute('aria-label', 'Filter')
    popup.style.right = 'auto'
    popup.style.left =
      clamp(
        filterButton.offsetLeft + filterButton.offsetParent.offsetLeft,
        6,
        frame.clientWidth - popup.offsetWidth - 6,
      ) + 'px'
  }
  function dateMatches(o, filter) {
    const day = calendarKey(o.created)
    return (!filter.from || day >= filter.from) && (!filter.to || day <= filter.to)
  }
  function applyDate(filter) {
    closePopup()
    dayFilter = filter
    active = activeAttachment = null
    render(true)
  }
  function showCalendar(trigger) {
    if (popup.dataset.kind === 'date') return closePopup()
    const control =
      trigger ||
      (bezel.clientWidth <= 452 ? $('moreMobile') : frame.querySelector('.app-rail [data-rail=date]'))
    pop('date', control, '<div id="calendar"></div>', 'dialog')
    setupCalendar($('calendar'), entries(which), dayFilter, applyDate)
  }
  function renderScope() {
    const wrap = $('scopeBar')
    $('listMode').hidden = which !== 'files'
    filterButton.setAttribute('aria-haspopup', inLibrary() ? 'dialog' : 'menu')
    filterButton.title = inLibrary() ? 'Filter by date' : 'Filter'
    filterButton.classList.toggle('active', typeFilter !== 'all' || !!dayFilter)
    const devices = which === 'devices'
    const device = devices
      ? `<select aria-label="From devices" id="devicesFilter"><option value="">All devices</option>${[...new Set(items.map((o) => o.device))].map((d) => `<option ${deviceFilter === d ? 'selected' : ''}>${safe(d)}</option>`).join('')}</select>`
      : ''
    wrap.innerHTML =
      device +
      (typeFilter === 'all'
        ? ''
        : `<button data-post-type="all" aria-label="Clear type filter">${icon(filters[typeFilter][1])}${filters[typeFilter][0]}${icon('X')}</button>`) +
      (dayFilter
        ? `<button data-act="clearDate">${icon('Calendar')}${safe(dayFilter.label)}${icon('X')}</button>`
        : '')
    if (inLibrary()) wrap.insertAdjacentHTML('beforeend', library.scope(which === 'audio'))
    wrap.hidden = !wrap.childElementCount
    if (devices)
      $('devicesFilter').onchange = (e) => {
        deviceFilter = e.target.value
        render(true)
      }
    $('layout-seg').hidden = which === 'audio'
  }
  function galleryFor(o) {
    const group = visible()
    return (group.includes(o) ? group : [o]).flatMap((entry) => entry.files).filter((f) => f.type === 'image')
  }
  async function showEntry(o, file) {
    if (!o) return
    closeDrawer(false)
    go(channel(o.channel), 'stream')
    select(o, file)
    followEnd = false
    const row = feed.querySelector('[data-id="' + o.id + '"]')
    const target = file && row.querySelector('[data-file="' + o.files.indexOf(file) + '"]')
    const anchor = target || row
    const center = () => anchor.scrollIntoView({ block: 'center', inline: 'nearest', behavior: 'instant' })
    safeFocus(target?.querySelector('.photo,.play,a') || row)
    center()
    const y = feed.scrollTop
    // Files captured locally may still be missing intrinsic dimensions.
    const pending = all('.solo img', feed).filter((img) => !img.complete)
    if (!pending.length) return
    await Promise.allSettled(pending.map((img) => img.decode()))
    if (row.isConnected && active === o.id && feed.scrollTop === y) center()
  }
  function showMatch() {
    const preview = $('quickPreview')
    preview.innerHTML = searchPreview(found[focused], { photo, fileHTML, format, symbols })
    preview.scrollTop = 0
    const thumb = preview.querySelector('[data-preview-index][aria-pressed=true]')
    if (thumb) thumb.parentElement.scrollLeft = thumb.offsetLeft - thumb.parentElement.offsetLeft - 4
    paintSound()
  }
  function switchMatch(index) {
    const hit = found[focused]
    const f = hit?.item?.files[index]
    if (!f) return
    hit.file = f
    $('match-' + focused).outerHTML = renderMatch(hit, focused)
    pointMatch(focused, false)
    safeFocus($('query'))
  }
  function pointMatch(index, scroll = true) {
    if (index < 0 || !found.length) return
    focused = index % found.length
    all('#matches .pick').forEach((row, i) => {
      row.classList.toggle('current', i === focused)
      row.setAttribute('aria-selected', i === focused)
      if (i === focused) {
        $('query').setAttribute('aria-activedescendant', row.id)
        if (scroll) row.scrollIntoView({ block: 'nearest', inline: 'nearest' })
      }
    })
    showMatch()
  }
  function jumpMatch(i) {
    const hit = found[i]
    if (hit?.channel) go(channel(hit.channel))
    else if (hit?.item) showEntry(hit.item, hit.file)
    else if (queryScope) clearScope()
  }
  function renderMatch({ item: o, file: f, channel: ch }, i) {
    const grid = $('matches').classList.contains('as-grid')
    const fig =
      f?.preview || f?.type === 'image'
        ? `<img alt="" src="${f.preview || f.src}">`
        : ch
          ? symbols.icon(ch)
          : icon(
              o.tabs
                ? 'PanelsTopLeft'
                : f?.type === 'video'
                  ? 'Play'
                  : f?.type === 'audio'
                    ? 'AudioLines'
                    : f
                      ? 'File'
                      : hyperlinks(o.text).length
                        ? 'Link'
                        : 'StickyNote',
            )
    const label = ch || (grid && f ? f.name : linkMetadata.get(o.text)?.title || o.text || f?.name || 'Item')
    const desc = ch
      ? 'Channel'
      : [o.channel, f?.name, ...o.files.filter((file) => file !== f).map((file) => file.name)]
          .filter(Boolean)
          .join(' / ')
    const fileInfo = f ? `data-id="${o.id}" data-file="${o.files.indexOf(f)}" draggable="true"` : ''
    return `<button class="pick" role="option" data-result="${i}" id="match-${i}" ${fileInfo}>
            ${fig}<span class="picked-text"><span>${safe(label)}</span><small>${safe(desc)}</small></span>
            <small>${ch ? '' : safe(o.day)}</small></button>`
  }
  function find() {
    found = searchWorkspace(
      $('query').value,
      queryScope,
      items,
      channels,
      serialise,
      hyperlinks,
      selection.isKept,
    )
    renderMatches(0)
  }
  function renderMatches(index) {
    $('query').removeAttribute('aria-activedescendant')
    $('matchTotal').textContent = found.length + ' result' + (found.length === 1 ? '' : 's')
    $('matches').innerHTML =
      found.map(renderMatch).join('') ||
      empty('No items found.', 'Search') +
        (queryScope ? '<button id="widen" class="pick">Search everywhere</button>' : '')
    if ($('widen')) $('widen').onclick = clearScope
    focused = -1
    $('matches').scrollTop = 0
    if (found.length) pointMatch(Math.max(0, index), index > 0)
    else showMatch()
    $('findJump').disabled = !found.length && !queryScope
    $('findJump').textContent = found.length || !queryScope ? 'Jump' : 'Search everywhere'
    $('findActions').disabled = !found.length
    if (!$('quickActions').hidden) matchActions(true)
  }
  function clearScope() {
    queryScope = ''
    $('removeScope')?.remove()
    $('query').placeholder = 'Find anything'
    find()
    safeFocus($('query'))
  }
  function cycleSearch() {
    const grid = $('matches').classList.toggle('as-grid')
    $('qfLayout').setAttribute('aria-pressed', grid)
    $('qfLayout').innerHTML = icon(grid ? 'List' : 'LayoutGrid')
    renderMatches(focused)
    safeFocus($('query'))
  }
  function matchAct(id) {
    const { item: o, file: f } = found[focused] || {}
    if (id === 'jump') return jumpMatch(focused)
    if (!o) return
    if (id === 'copy') {
      if (f) selection.copyFiles([f])
      else copyText(hyperlinks(o.text)[0] || o.text)
    }
    if (id === 'copyText') copyText(o.text)
    if (id === 'download' && f) {
      const a = document.createElement('a')
      a.href = f.src
      a.download = f.name
      a.click()
    }
    if (id === 'inspect') {
      close()
      info(o, f)
    }
    if (id === 'around') {
      close()
      actions.around(o)
    }
    if (id === 'shelf') {
      if (f) selection.keep([f])
      else selection.keepPost(o)
      say('On the shelf.')
    }
    if (id === 'pin') toggle(o, 'pinned')
    if ($('quickActions')) matchActions(false)
  }
  function matchActions(open) {
    const menu = $('quickActions'),
      { item: o, file: f } = found[focused] || {}
    menu.hidden = !open
    $('findActions').setAttribute('aria-expanded', open)
    if (!open) return safeFocus($('query'))
    const opts = [['jump', 'ArrowUpRight', 'Jump to Item']]
    if (o) {
      if (f) {
        opts.push(
          ['copy', 'Copy', f.type === 'image' ? 'Copy Image' : 'Copy File Link'],
          ['download', 'Download', 'Save to Downloads'],
        )
      } else if (hyperlinks(o.text).length) opts.push(['copy', 'Link', 'Copy Link'])
      if (o.text && o.text !== hyperlinks(o.text)[0]) opts.push(['copyText', 'FileText', 'Copy Text'])
      opts.push(['shelf', 'Layers', 'Add to Shelf'], ['around', 'Clock', 'Saved around this time'])
      opts.push(
        ['pin', o.pinned ? 'PinOff' : 'Pin', o.pinned ? 'Unpin' : 'Pin'],
        ['inspect', 'Info', 'Inspector'],
      )
    }
    menu.innerHTML = opts
      .map(
        ([id, glyph, title]) =>
          `<button role="menuitem" data-find-action="${id}">${icon(glyph)}<span>${safe(title)}</span></button>`,
      )
      .join('')
    safeFocus(menu.querySelector('button'))
  }
  function search(str = '', scope = '') {
    queryScope = scope
    modal(
      'Quick Find',
      '<div id="matches" role="listbox" aria-label="Results"></div><section id="quickPreview" aria-label="Preview"></section>',
      true,
    )
    const input = $('query')
    input.value = str
    input.oninput = find
    input.placeholder = scope ? 'Find in ' + scope : 'Find anything'
    input.setAttribute('role', 'combobox')
    input.setAttribute('aria-expanded', 'true')
    input.setAttribute('aria-controls', 'matches')
    if (scope) {
      input.insertAdjacentHTML(
        'beforebegin',
        `<button aria-label="Remove channel scope" id="removeScope"><span>In ${safe(scope)}</span>${icon('X')}</button>`,
      )
      $('removeScope').onclick = clearScope
    }
    dialog.insertAdjacentHTML(
      'beforeend',
      `<footer id="qfBar">
        <span id="matchTotal"></span>
        <button id="qfLayout" title="Switch view" aria-label="Switch view" aria-pressed="false">${icon('LayoutGrid')}</button>
        <button id="findActions" aria-haspopup="menu" aria-expanded="false">Actions</button>
        <button id="findJump">Jump</button>
      </footer><div role="menu" aria-label="Actions" id="quickActions" hidden></div>`,
    )
    $('findJump').onclick = () => jumpMatch(focused)
    $('findActions').onclick = () => matchActions($('quickActions').hidden)
    $('qfLayout').onclick = cycleSearch
    $('matches').onpointermove = (e) => {
      const row = e.target.closest('[data-result]')
      if (row && Number(row.dataset.result) !== focused && $('quickActions').hidden)
        pointMatch(Number(row.dataset.result), false)
    }
    find()
  }
  function createChannel() {
    modal(
      'New channel',
      '<form class="inline-form" id="channelForm"><input type="text" autocomplete="off" aria-label="Channel name" placeholder="Channel name" maxlength="42" id="newName" required><button type="submit" class="comp-save">Create</button></form>',
    )
    $('channelForm').onsubmit = (e) => {
      e.preventDefault()
      const title = $('newName').value.replace(/^#+/, '').trim()
      if (!title) {
        say('Enter a channel name.')
        return
      }
      const prior = channels.find((c) => c.toLowerCase() === title.toLowerCase())
      if (!prior) channels.push(title)
      go(channel(prior || title))
      $('clearDemo').hidden = false
      composer.focus({ preventScroll: true })
    }
  }

  function drawPane(keepScroll = false) {
    const prior = keepScroll ? drawer.querySelector('.drawer-scroll')?.scrollTop : 0
    const o = lookup(pane?.id)
    if (pane?.id && !o) pane = null
    drawer.hidden = !pane
    frame.classList.toggle('with-drawer', !!pane)
    frame.classList.toggle('inspector-open', pane?.kind === 'inspector')
    drawer.dataset.kind = pane?.kind || ''
    sidebar(false)
    syncRail()
    if (!pane) {
      drawer.replaceChildren()
      return
    }
    const { kind } = pane
    drawer.setAttribute(
      'aria-label',
      kind === 'inspector'
        ? 'Item inspector'
        : kind === 'pinned'
          ? 'Pinned items in ' + which.slice(1)
          : 'Saved around this time',
    )
    drawer.innerHTML =
      kind === 'pinned'
        ? drawers.pins(channelPins())
        : kind === 'around'
          ? drawers.timeline(items, o, pane.minutes)
          : drawers.inspector(o, pane.index)
    const scroll = drawer.querySelector('.drawer-scroll')
    const selected = drawer.querySelector('.att-switch [aria-pressed=true]')
    if (selected)
      selected.parentElement.scrollLeft = selected.offsetLeft - selected.parentElement.offsetLeft - 4
    const marker = drawer.querySelector('[data-anchor]')
    if (marker && !keepScroll)
      scroll.scrollTop = marker.offsetTop - scroll.offsetTop - scroll.clientHeight / 3
    else scroll.scrollTop = prior || 0
    paintSound()
  }
  function showDrawer(state) {
    dump.back(false)
    if (narrow) tools.preserve()
    if (!pane) drawerTrigger = document.activeElement
    closePopup()
    keepPosition(() => {
      pane = state
      drawPane()
    })
    if (narrow) safeFocus(drawer.querySelector('button') || drawer)
  }
  function closeDrawer(restore = true) {
    if (!pane) return false
    const shouldFocus = drawer.contains(document.activeElement) || narrow
    const source = drawerTrigger
    drawerTrigger = null
    keepPosition(() => {
      pane = null
      drawPane()
    })
    if (restore && shouldFocus) safeFocus(source?.isConnected ? source : rowFor(active) || feed)
    return true
  }
  function info(o, f) {
    if (!o) return say('No items to inspect')
    const file = relevant(o, f)
    select(o, file)
    showDrawer({ kind: 'inspector', id: o.id, index: Math.max(0, o.files.indexOf(file)) })
  }
  function inspectCurrent(key = false) {
    if (pane?.kind === 'inspector' && (!key || !active || active === pane.id)) return closeDrawer()
    const target = toolbarItem()
    const pickedFile = [...picked].find((f) => target?.files.includes(f))
    info(
      target,
      activeAttachment || pickedFile || (inLibrary() ? library.rows.find((r) => r.o === target)?.f : null),
    )
  }
  function pinned() {
    if (!which.startsWith('#')) go(which === 'pinned' ? 'everything' : 'pinned')
    else if (pane?.kind === 'pinned') closeDrawer()
    else showDrawer({ kind: 'pinned' })
  }
  function saveNote(textarea) {
    const o = lookup(textarea.closest('[data-id]')?.dataset.id)
    if (!o || o.text === textarea.value) return
    o.text = textarea.value
    $('note-status').textContent = 'Saved'
    $('clearDemo').hidden = false
    render()
  }
  on(drawer, 'focusout', (e) => {
    if (e.target.id === 'inspector-note-input') saveNote(e.target)
  })
  on(drawer, 'input', (e) => {
    if (e.target.id === 'inspector-note-input') $('note-status').textContent = ''
  })
  function changeTag(target, add) {
    const o = lookup(pane.id)
    const owner = target.dataset.scope === 'file' ? o.files[pane.index] : o
    const value = (add ? target.value : target.dataset.untag).replace(/^#+/, '').trim()
    if (!value) {
      target.remove()
      return
    }
    if (add)
      owner.tags = [
        ...new Set([
          ...(owner.tags || []),
          ...value
            .split(/[,;\n]+/)
            .map((s) => s.trim().replace(/^#+/, ''))
            .filter(Boolean),
        ]),
      ]
    else owner.tags = owner.tags.filter((t) => t !== value)
    $('clearDemo').hidden = false
    render()
    drawPane(true)
  }
  function inputTag(btn) {
    const input = document.createElement('input')
    input.dataset.scope = btn.dataset.addTag
    input.autocomplete = 'off'
    input.placeholder = 'Tag'
    input.setAttribute('aria-label', btn.getAttribute('aria-label'))
    input.maxLength = 80
    input.onblur = () => input.remove()
    btn.before(input)
    input.focus()
  }
  function forgetFile(f, o) {
    if (f === sound) {
      player.pause()
      pickSound(samples[0])
    }
    if (f === cover) dress(files['scales.jpg'])
    if (f.source) retire(f.src)
  }
  function forget(o) {
    if (o.tabs) dump.reset()
    for (const f of o.files) forgetFile(f, o)
    items = items.filter((obj) => o !== obj)
  }
  function confirmDelete(o, file) {
    const title = file ? 'Remove this file?' : 'Delete entire post?'
    const label = file ? file.name : o.text || o.files[0]?.name || ''
    modal(
      title,
      `<p class="confirm-subject">${safe(label)}</p><div class="confirm-buttons">
        <button data-act="close">Cancel</button>
        <button class="comp-save" id="confirmDelete">${file ? 'Remove' : 'Delete'}</button></div>`,
    )
    $('confirmDelete').onclick = () => {
      close()
      if (file && (o.files.length > 1 || o.text || o.tabs)) {
        forgetFile(file, o)
        o.files = o.files.filter((f) => f !== file)
        if (activeAttachment === file) activeAttachment = o.files[0]
        if (pane?.id === o.id) {
          pane.index = Math.max(0, Math.min(pane.index, o.files.length - 1))
          drawPane()
        }
      } else {
        if (pane?.id === o.id) closeDrawer()
        forget(o)
      }
      $('clearDemo').hidden = false
      render()
      sculpture?.setArt(pics())
    }
  }
  function copyText(text, feedback = 'Copied.') {
    if (!text) return
    const done = () => say(feedback)
    function fallback() {
      const t = document.createElement('textarea')
      t.value = text
      t.style.position = 'absolute'
      const old = document.activeElement
      ;(detailsOpen ? dialog : frame).appendChild(t)
      t.select()
      const ok = document.execCommand('copy')
      t.remove()
      safeFocus(old)
      if (ok) done()
      else say('Select the text to copy.')
    }
    if (navigator.clipboard?.writeText) navigator.clipboard.writeText(text).then(done, fallback)
    else fallback()
  }
  function settingRows(rows) {
    return (
      '<dl class="strip-details">' +
      rows
        .map(([name, value]) => '<div><dt>' + safe(name) + '</dt><dd>' + safe(value) + '</dd></div>')
        .join('') +
      '</dl>'
    )
  }
  const actions = {
    search: () => search(),
    close,
    devices: () => go('devices'),
    connection: () =>
      modal(
        'Hub connection',
        settingRows([
          ['Tailscale', 'studio.tail0000.ts.net'],
          ['Hub', 'Studio'],
        ]) +
          '<button class="pick" data-act="devices">' +
          icon('Monitor') +
          'From devices</button>',
      ),
    storage: () =>
      modal(
        'Storage',
        settingRows([
          ['Library', '~/.wzyrm/'],
          ['Originals', $('demoStats').textContent],
          ['Items', items.length],
        ]) +
          '<button class="pick" data-go="files">' +
          icon('HardDrive') +
          'Files</button>',
      ),
    shortcuts: () => {
      const mod = /mac|iphone|ipad/i.test(navigator.platform) ? 'Cmd' : 'Ctrl'
      modal(
        'Keyboard shortcuts',
        settingRows([
          ['Quick Find', mod + ' + K'],
          ['Find in channel', mod + ' + F'],
          ['Inspector', 'I'],
          ['Switch view', mod + ' + Shift + G'],
          ['Pinned', mod + ' + Shift + P'],
          ['Toggle sidebar', mod + ' + \\'],
          ['Quiet mode', mod + ' + Shift + .'],
          ['Keyboard shortcuts', '?'],
        ]),
      )
    },
    date: () => showCalendar(popup.dataset.kind === 'filter' ? filterButton : null),
    ...selection.actions,
    shelf: () => {
      dump.back(false)
      sidebar(false)
      selection.actions.shelf()
    },
    pinned,
    tabdump() {
      dump.open()
      dialog.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    },
    inspectTabs: (o) => dump.inspect(o),
    listen: (o, f) => {
      select(o, f, true)
      if (library.auto) startSound(f, true)
    },
    inline: (o, f) => library.previewFile(o, f),
    clearDate: () => applyDate(''),
    quiet: toggleQuiet,
    inspector: () => inspectCurrent(),
    closeDrawer: () => closeDrawer(),
    around: (o) => showDrawer({ kind: 'around', id: o.id, minutes: 60 }),
    info,
    pin: (o) => toggle(o, 'pinned'),
    shelve: (o) => toggle(o, 'shelf'),
    image: (o, f) => seeFile(f, galleryFor(o)),
    video: (o, f, btn) => playInline(btn, f),
    play: (o, f) => startSound(f),
    remove: (o) => confirmDelete(o),
    removeFile: (o, f) => confirmDelete(o, f),
    copy: (o) => copyText(o.text),
    restart: () =>
      modal(
        'Start over?',
        '<div class="about">Discard your changes?</div><button class="pick" data-act="resetAll">' +
          icon('RotateCcw') +
          'Start over</button><button class="pick" data-act="close">' +
          icon('X') +
          'Cancel</button>',
      ),
    resetAll: () => {
      close()
      player.pause()
      closeDrawer(false)
      tools.discard()
      for (const o of items.filter((o) => o.mine)) forget(o)
      pickSound(samples[0])
      player.currentTime = 0
      initialise()
      sculpture?.setArt(artworks)
      dress(files['scales.jpg'])
    },
  }
  function toggle(o, key) {
    o[key] = !o[key]
    if (key === 'shelf' && o.shelf) selection.setOpen(true)
    if (key === 'pinned') o.pinOrder = o.pinned ? ++lastPin : 0
    if (detailsOpen) close()
    if (pane?.kind === 'inspector' && pane.id === o.id) drawPane(true)
    $('clearDemo').hidden = false
    render()
    say(
      key === 'pinned' ? (o.pinned ? 'Pinned.' : 'Unpinned.') : o.shelf ? 'On the shelf.' : 'Off the shelf.',
    )
  }
  let lastFileRow
  on(frame, 'click', (e) => {
    if (e.target.matches('video[controls]')) return
    const previousFileRow = lastFileRow
    lastFileRow = null
    const btn = e.target.closest('button')
    const root = e.target.closest('[data-id]')
    const o = root ? lookup(root.dataset.id) : toolbarItem()
    const index = e.target.closest('[data-file]')?.dataset.file
    const f = o?.files[index]
    if (btn?.dataset.read) return readAction(btn, o)
    if (btn?.matches('[data-sort],[data-kind-filter],[data-ext-filter],[data-library]'))
      return library.control(btn, toggleAll)
    if (
      f &&
      !detailsOpen &&
      (btn?.matches('[data-pick-file]') ||
        ((e.ctrlKey || e.metaKey || e.shiftKey) &&
          !e.target.closest('input,a,textarea') &&
          root?.closest('#pane-scroll,#workspaceDrawer')))
    ) {
      e.preventDefault()
      select(o, f)
      toggleFile(o, f, e.shiftKey)
      return
    }
    if (f && !btn && root?.matches('.file-row')) {
      if (e.detail === 2 && previousFileRow === root) {
        library.close()
        info(o, f)
      } else {
        lastFileRow = root
        library.previewFile(o, f, true)
      }
      return
    }
    if (e.target === feed || e.target.matches('.entries,.day-div')) clearSelection()
    if (root && feed.contains(root) && getSelection()?.isCollapsed !== false) {
      select(o, f)
      if (!e.target.closest('button,a,input,textarea,select')) safeFocus(root)
    }
    if (!btn) {
      if (f && root?.classList.contains('sample-row') && !e.target.closest('a,input')) actions.listen(o, f)
      if (
        root?.classList.contains('peek-post') &&
        !e.target.closest('a,input,textarea,select,.link-card') &&
        getSelection()?.isCollapsed !== false
      )
        showEntry(o)
      return
    }
    const d = btn.dataset
    if (d.rail && popup.contains(btn)) closePopup()
    if (d.previewIndex != null) switchMatch(+d.previewIndex)
    else if (d.result != null) jumpMatch(+d.result)
    else if (d.findAction) matchAct(d.findAction)
    else if (d.channel != null) go(channel(channels[+d.channel]))
    else if (d.view) go(d.view)
    else if (d.go) go(d.go)
    else if (d.layout) switchLayout(d.layout)
    else if (d.postType) applyType(d.postType)
    else if (d.jump) showEntry(lookup(d.jump))
    else if (d.tag || d.navTag) go('!' + (d.navTag || d.tag.slice(1)))
    else if (d.ext) search('ext:' + d.ext)
    else if (d.addTag) inputTag(btn)
    else if (d.untag) changeTag(btn, false)
    else if (d.switch != null) {
      pane.index = Number(d.switch)
      if (o.id === active) activeAttachment = o.files[pane.index]
      drawPane(true)
      safeFocus(drawer.querySelector('[aria-pressed=true][data-switch]'))
    } else if (d.range) {
      pane.minutes = Number(d.range)
      drawPane()
      safeFocus(drawer.querySelector('[aria-pressed=true][data-range]'))
    } else if (d.rail || d.act) actions[d.rail || d.act]?.(o, f, btn)
  })
  $('add-chan-btn').onclick = createChannel
  $('sb-qf-btn').onclick = () => search()
  $('toggle-sb-btn').onclick = toggleSide
  $('dismissSidebar').onclick = () => sidebar(false)
  $('sb-theme').onclick = () => {
    const isLight = bezel.classList.toggle('light')
    $('sb-theme').innerHTML = icon(isLight ? 'Moon' : 'Sun')
  }
  veil.onclick = (e) => {
    if (e.target === veil) close()
  }
  on(frame, 'input', (ev) => {
    if (!ev.target.hasAttribute('data-seek')) return
    const t = ev.target
    const f = lookup(t.closest('[data-id]').dataset.id)?.files[+t.closest('[data-file]').dataset.file]
    if (!f) return
    if (sound !== f || !player.getAttribute('src')) {
      const resume = !player.paused
      pickSound(f)
      if (resume) startSound(f, true)
    }
    const where = t.value / 1000
    if (Number.isFinite(player.duration)) player.currentTime = where * player.duration
    else if (f.duration) player.currentTime = where * f.duration
    paintSound()
  })
  function addCopies(list, ch) {
    const added = []
    for (const file of list) {
      const base = file.base || file
      const copy = Object.create(base)
      copy.base = base
      copy.tags = [...(file.tags || [])]
      if (file.source) copy.src = own(file.source)
      const post = add(ch, 'Today', stamp(), 'This browser', '', [copy], false, false, true)
      added.push(post)
      items.unshift(post)
    }
    $('clearDemo').hidden = false
    clearSelection()
    render()
    if (added.some((o) => o.files[0].type === 'image')) sculpture?.setArt(pics())
    say('Added ' + added.length + (added.length === 1 ? ' item to ' : ' items to ') + ch, 'Undo', () => {
      for (const post of added)
        if (items.includes(post)) {
          if (pane?.id === post.id) closeDrawer()
          forget(post)
        }
      render()
      sculpture?.setArt(pics())
    })
  }
  let dragFiles = [],
    dropTarget
  const dropSelector = '[data-channel],[data-act="shelf"],[data-rail="shelf"],#shelfDock'
  function markDrop(target) {
    if (target === dropTarget) return
    dropTarget?.classList.remove('file-drop')
    dropTarget = target
    dropTarget?.classList.add('file-drop')
  }
  on(frame, 'dragstart', (ev) => {
    const file = ev.target.closest('.select-count') ? [...picked][0] : fileAt(ev.target)
    if (!file || !ev.dataTransfer) return
    dragFiles = picked.has(file) ? [...picked] : [file]
    if (file.type === 'image' || file.type === 'audio') {
      draggingArt = file
      document.body.classList.toggle('feeding-sound', file.type === 'audio')
      document.body.classList.add('feeding')
    }
    const urls = dragFiles.map((f) => f.src)
    ev.dataTransfer.clearData()
    if (dragFiles.length === 1)
      ev.dataTransfer.setData('DownloadURL', file.mime + ':' + file.name.replace(/:/g, '_') + ':' + file.src)
    ev.dataTransfer.setData('text/uri-list', urls.join('\r\n'))
    ev.dataTransfer.setData('text/plain', urls.join('\n'))
    ev.dataTransfer.effectAllowed = 'copy'
  })
  function stamp() {
    return new Date().toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit', hour12: true })
  }
  async function waveform(f, source) {
    try {
      const waves = await wavePeaks(source, () => fileURLs.has(f.src))
      if (!fileURLs.has(f.src)) return
      if (waves) {
        Object.assign(f, waves)
        render()
        return
      }
      if (source.size > 8000000 || !window.OfflineAudioContext) return
      const ctx = new OfflineAudioContext(1, 1, 24000)
      const b = await ctx.decodeAudioData(await source.arrayBuffer())
      if (!fileURLs.has(f.src)) return
      f.duration = b.duration
      const channel = b.getChannelData(0),
        buckets = Array(158).fill(0)
      for (let i = 0; i < channel.length; i += Math.max(1, Math.floor(channel.length / 350000))) {
        const j = Math.floor((i / channel.length) * 158)
        buckets[j] = Math.max(buckets[j], Math.abs(channel[i]))
      }
      f.peaks = buckets
      render()
    } catch {}
  }
  const isSound = (file) =>
    file.type.startsWith('audio/') ||
    /\.(?:wav|mp3|mp4a|m4a|flac|opus|ogg|aac|aif|aiff|wave)$/i.test(file.name)
  const uploadType = (file) =>
    /^image\/(jpeg|png|gif|webp|avif|bmp|apng)$/i.test(file.type)
      ? 'image'
      : /^video\/(mp4|webm|ogg|quicktime)$/i.test(file.type)
        ? 'video'
        : isSound(file)
          ? 'audio'
          : 'file'
  function focusComposer() {
    dump.back(false)
    if (quiet) toggleQuiet()
    if (narrow) closeDrawer(false)
    sidebar(false)
    safeFocus(composer)
  }
  function save(
    list,
    value,
    toCover = false,
    backgroundChannel = '',
    split = false,
    redirect = '',
    direct = false,
  ) {
    if (!list.length && !value) return
    const uploads = list.map((file) => ({
      name: file.name,
      size: file.size,
      type: uploadType(file),
      mime: file.type || 'application/octet-stream',
      source: file,
      src: own(file),
    }))
    const ch = backgroundChannel || redirect || destination.value || 'general'
    const grouped = split && uploads.length > 1 ? uploads.map((f) => [f]) : [uploads]
    const tags = bodyTags(value)
      .map((t) => '#' + t)
      .join(' ')
    let item
    for (const [i, batch] of grouped.entries()) {
      item = add(ch, 'Today', stamp(), 'This browser', i ? tags : value, batch, false, false, true)
      items.unshift(item)
    }
    $('clearDemo').hidden = false
    render()
    if (!backgroundChannel) {
      if (!direct) capture.select(composerChannel())
      if (which === channel(ch)) {
        const row = rowFor(item.id)
        if (row) row.dataset.new = 'true'
        if (row && isStream()) {
          followEnd = true
          pinEnd()
        } else if (row) feed.scrollTop = 0
      } else {
        say('Saved to ' + ch, 'Jump', () => showEntry(item))
      }
    }
    const single = uploads.find((f) => f.type === 'audio')
    if (single && (toCover || backgroundChannel)) startSound(single, true)
    if (uploads.some((f) => f.type === 'image')) sculpture?.setArt(pics())
    uploads.forEach((f, i) => {
      if (f.type === 'audio') waveform(f, list[i])
      if (f.type === 'image') {
        const image = new Image()
        image.onload = () => {
          if (!fileURLs.has(f.src)) return
          f.dimensions = [image.naturalWidth, image.naturalHeight]
          pinEnd()
        }
        image.src = f.src
      }
    })
    if (toCover && uploads.some((f) => f.type === 'image'))
      dress(
        uploads.find((f) => f.type === 'image'),
        !stage?.open,
      )
  }
  const library = createLibrary({
    symbols,
    feed,
    on,
    photo,
    check,
    fileHTML,
    saveLink,
    button,
    rerender: render,
    focusFile: (o, f) => select(o, f, true),
  })
  const capture = captureDraft({
    symbols,
    composer,
    destination,
    on,
    focus: focusComposer,
    uploadType,
    changed: () => {
      $('clearDemo').hidden = false
    },
    send: (list, text, split, ch) => save(list, text, false, '', split, ch),
  })
  const tools = captureTools({
    symbols,
    on,
    frame,
    popup,
    closePopup,
    pop,
    destination,
    capture,
    say,
    channels: () => channels,
  })
  for (const dialog of all('dialog'))
    on(dialog, 'beforetoggle', (e) => {
      if (e.newState === 'open') {
        tools.preserve()
        closePopup()
      }
    })
  function saveTracks(list) {
    const audio = list.filter(isSound)
    if (!audio.length) {
      audioMessage('Choose an audio file.')
      return
    }
    save(audio, '', false, 'sound')
  }
  function saveToZone(list) {
    const sights = list.filter((file) => ['image', 'video'].includes(uploadType(file)))
    if (!sights.length || list.some(isSound)) saveTracks(list)
    if (!sights.length) return
    save(sights, '', false, destination.value || 'general')
    $('zone').dispatchEvent(new Event('expose'))
  }
  $('musicPick').onchange = (e) => {
    if (e.target.files.length) saveTracks(Array.from(e.target.files))
    e.target.value = ''
  }
  let draggingArt = null
  function accepts(e) {
    return (
      !dragFiles.length &&
      !detailsOpen &&
      !$('frame').open &&
      !$('downloads').open &&
      e.dataTransfer.types.includes('Files')
    )
  }
  on(document, 'dragenter', (e) => {
    if (!accepts(e)) return
    e.preventDefault()
    dragLevel++
    if (stage?.open || stage?.rear || $('info').open || $('zone').open) {
      document.body.classList.add('loading-music')
      return
    }
    $('dropLabel').textContent = 'Save to ' + destination.value
    $('drop').hidden = false
  })
  on(document, 'dragover', (e) => {
    const hungry = !!e.target.closest?.('#wyrm')
    document.body.classList.toggle('hungry', hungry)
    const target = e.target.closest?.(dropSelector)
    if (dragFiles.length) {
      markDrop(target)
      e.preventDefault()
      e.dataTransfer.dropEffect = target || (hungry && draggingArt) ? 'copy' : 'none'
      return
    }
    if (target?.dataset.channel != null && accepts(e)) {
      markDrop(target)
      $('drop').hidden = true
    } else if (dropTarget) {
      markDrop()
      $('drop').hidden = !accepts(e)
    }
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    e.dataTransfer.dropEffect = accepts(e) ? 'copy' : 'none'
  })
  function hideDrop() {
    markDrop()
    dragLevel = 0
    $('drop').hidden = true
    document.body.classList.remove('hungry', 'loading-music')
  }
  on(document, 'dragleave', (e) => {
    if ((!dragFiles.length && --dragLevel <= 0) || !e.relatedTarget) hideDrop()
  })
  function endFeed() {
    dragFiles = []
    draggingArt = null
    document.body.classList.remove('feeding', 'hungry', 'feeding-sound')
  }
  on(document, 'dragend', () => {
    hideDrop()
    endFeed()
  })
  on(document, 'drop', (e) => {
    hideDrop()
    const hungry = !!e.target.closest?.('#wyrm')
    const f = draggingArt
    const dragged = dragFiles
    endFeed()
    if (dragged.length) {
      e.preventDefault()
      const target = e.target.closest?.(dropSelector)
      if (target?.dataset.channel != null) addCopies(dragged, channels[+target.dataset.channel])
      else if (target) selection.keep(dragged)
      else if (hungry && f) {
        if (f.type === 'audio') {
          startSound(f, true)
          if (!stage.open) $('unzip').click()
        } else dress(f, true)
      }
      return
    }
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    if (!accepts(e) || !e.dataTransfer.files.length) return
    const dropped = Array.from(e.dataTransfer.files)
    if ($('zone').open) return saveToZone(dropped)
    if ($('info').open) return saveTracks(dropped)
    if (stage.open || stage.rear) {
      const media = dropped.filter(
        (f) => isSound(f) || /^image\/(jpeg|png|gif|webp|avif|bmp|apng)$/i.test(f.type),
      )
      if (media.length) save(media, '', true, 'sound')
      else audioMessage('Choose an audio file or a picture.')
      return
    }
    const target = e.target.closest?.('[data-channel]')
    if (hungry) {
      save(dropped, '', true, 'sound')
      if (dropped.every(isSound)) $('unzip').click()
    } else if (target) save(dropped, '', false, '', false, channels[+target.dataset.channel], true)
    else capture.append(dropped)
  })
  on(document, 'paste', (e) => {
    if ($('zone').open && !$('frame').open && e.clipboardData?.files.length) {
      e.preventDefault()
      saveToZone(Array.from(e.clipboardData.files))
      return
    }
    if (
      detailsOpen ||
      stage?.rear ||
      document.body.classList.contains('inside') ||
      document.querySelector('dialog[open]')
    )
      return
    if (isEditing(e.target) && e.target !== composer) return
    const list = e.clipboardData?.files
    if (list?.length) {
      e.preventDefault()
      capture.append(Array.from(list))
      return
    }
    const input = e.clipboardData?.getData('text/plain')
    if (input && !e.target.matches('input,textarea,select')) {
      e.preventDefault()
      focusComposer()
      composer.setRangeText(input, composer.selectionStart, composer.selectionEnd, 'end')
      capture.update()
    }
  })
  function findKey(e, key, mod) {
    const actions = $('quickActions')
    if (mod && key === 'j' && found[focused]) {
      e.preventDefault()
      matchActions(actions.hidden)
      return true
    }
    if (!actions.hidden) {
      if (key === 'escape' || key === 'tab') {
        e.preventDefault()
        matchActions(false)
        return true
      }
      if (key === 'arrowup' || key === 'arrowdown') {
        e.preventDefault()
        const rows = all('button', actions)
        safeFocus(
          rows[
            (rows.indexOf(document.activeElement) + rows.length + (key === 'arrowup' ? -1 : 1)) % rows.length
          ],
        )
        return true
      }
    }
    if (mod && key === 'c' && found[focused]?.item && $('query').selectionStart === $('query').selectionEnd) {
      e.preventDefault()
      matchAct('copy')
      return true
    }
    if (mod && key === 'd' && found[focused]?.file) {
      e.preventDefault()
      matchAct('download')
      return true
    }
    if (mod && e.shiftKey && key === 's') {
      e.preventDefault()
      matchAct('shelf')
      return true
    }
    if (mod && e.shiftKey && key === 'g') {
      e.preventDefault()
      cycleSearch()
      return true
    }
    if (e.altKey && !mod && (key === 'arrowleft' || key === 'arrowright')) {
      const hit = found[focused]
      if (hit?.file) {
        e.preventDefault()
        const list = hit.item.files
        switchMatch((list.indexOf(hit.file) + list.length + (key === 'arrowright' ? 1 : -1)) % list.length)
        return true
      }
    }
    if (e.target !== $('query')) return false
    if (key === 'backspace' && queryScope && !e.target.selectionStart && !e.target.selectionEnd) {
      e.preventDefault()
      clearScope()
      return true
    }
    if (key === 'enter') {
      e.preventDefault()
      jumpMatch(focused)
      return true
    }
    const grid = $('matches').classList.contains('as-grid')
    if (
      found.length &&
      (key === 'arrowup' ||
        key === 'arrowdown' ||
        (grid && !e.target.value && (key === 'arrowright' || key === 'arrowleft')))
    ) {
      e.preventDefault()
      const forward = key === 'arrowdown' || key === 'arrowright'
      const step =
        grid && ['arrowup', 'arrowdown'].includes(key)
          ? getComputedStyle($('matches')).gridTemplateColumns.split(' ').length
          : 1
      pointMatch((focused + found.length + (forward ? step : -step)) % found.length)
      return true
    }
    return false
  }

  const spacePreview = createSpacePreview(
    ({ o, f }) => {
      if (!detailsOpen && !document.querySelector('dialog[open]')) seeFile(f, galleryFor(o))
    },
    () => $('frame').close(),
  )
  on(document, 'keyup', (e) => {
    if (e.key === ' ') spacePreview.release()
  })
  on(window, 'blur', () => spacePreview.cancel())
  on($('frame'), 'keydown', (e) => {
    if (e.target === $('frameVideo') || e.altKey || e.ctrlKey || e.metaKey || $('zone').open) return
    if (e.key === ' ' && !e.shiftKey) {
      e.preventDefault()
      if (!e.repeat) $('frame').close()
    } else if (e.key.toLowerCase() === 's' && e.shiftKey) {
      const f = lightbox[frameIndex]
      if (entryFor(f) && !e.repeat) {
        e.preventDefault()
        selection.keep([f])
      }
    }
  })
  function fileAt(el) {
    const o = lookup(el?.closest('[data-id]')?.dataset.id)
    return o?.files[+el?.closest('[data-file]')?.dataset.file]
  }
  function moveFocus(e, rows) {
    const next = ['ArrowDown', 'ArrowRight'].includes(e.key)
    const direction = next ? 1 : -1
    const index =
      rows.indexOf(e.target.closest('.msg')) >= 0
        ? rows.indexOf(e.target.closest('.msg'))
        : rows.indexOf(rowFor(active))
    let target = rows[index]
    if (e.key === 'Home') target = rows[0]
    else if (e.key === 'End') target = rows.at(-1)
    else if (index === -1) {
      const ordered = next ? rows : rows.slice().reverse()
      target = inLibrary() ? ordered[0] : ordered.find((el) => inView(el, feed)) || ordered[0]
    } else if (layout === 'grid') target = sheet.move(index, e.key) || target
    else target = rows[index + direction] || target
    const o = lookup(target.dataset.id)
    const f = fileAt(target)
    if (e.shiftKey && f && which !== 'audio')
      selection.extend(rows.map(fileAt).filter(Boolean), fileAt(rows[index] || rows[0]) || f, f)
    else selection.endRange()
    if (
      layout === 'list' &&
      feed.querySelector('.inline-preview') &&
      target.getAttribute('aria-expanded') !== 'true'
    ) {
      library.previewFile(o, f)
    } else select(o, f, true)
    if (which === 'audio' && library.auto && target !== rows[index]) startSound(f, true)
  }
  function feedKey(e, key) {
    if (frame.classList.contains('side-visible') || (narrow && pane)) return false
    const inside = feed.contains(e.target)
    if (
      !inside &&
      e.target !== document.body &&
      !e.target.closest('#layout-seg,#listMode,[data-view],#libraryTools')
    )
      return false
    const moving =
      key === 'arrowup' ||
      key === 'arrowdown' ||
      (layout === 'grid' && ['arrowright', 'arrowleft'].includes(key)) ||
      (!isStream() && ['home', 'end'].includes(key))
    if (moving) {
      if (e.shiftKey && layout !== 'grid' && layout !== 'list') return false
      const rows = all('.msg', feed)
      if (!rows.length) return false
      moveFocus(e, rows)
      return true
    }
    if (which === 'audio' && key === 'l' && !e.shiftKey) {
      if (!e.repeat) $('libraryTools').querySelector('[data-library=loop]').click()
      return true
    }
    if (!['x', ' ', 'enter'].includes(key)) return false
    const control = e.target.closest('a,button')
    const photo =
      key === ' ' &&
      !e.shiftKey &&
      (e.target.closest('.photo') || (!control && feed.querySelector('.photo:hover')))
    if (control && !photo) return false
    const target = photo || e.target.closest('.msg') || rowFor(active)
    const o = lookup(target?.closest('[data-id]')?.dataset.id) || toolbarItem()
    if (!o) return false
    const f = fileAt(target) || relevant(o, activeAttachment)
    if ((layout === 'list' || layout === 'grid') && f && (key === 'x' || (key === ' ' && e.shiftKey))) {
      if (!e.repeat) toggleFile(o, f, false)
      return true
    }
    if (e.shiftKey || key === 'x') return false
    if (target?.querySelector('[data-read]') && !f) {
      if (!e.repeat) target.querySelector('[data-read]').click()
      return true
    }
    if (o.text === book.clip.url && key === ' ') {
      if (!e.repeat) rowFor(o.id)?.querySelector('.clip-poster:not([hidden])')?.click()
      return true
    }
    if (layout === 'list' && f && !photo) {
      if (!e.repeat) {
        if (key === 'enter') info(o, f)
        else library.previewFile(o, f)
      }
      return true
    }
    if (key !== ' ' && !(layout === 'grid' && target)) return false
    if (!e.repeat) {
      if (f && visual(f)) {
        select(o, f)
        if (f.type === 'video') {
          const button = rowFor(o.id, f)?.querySelector('.photo[data-file="' + o.files.indexOf(f) + '"]')
          playInline(button, f)
        } else if (key === 'enter') seeFile(f, galleryFor(o))
        else spacePreview.press({ o, f })
      } else if (f?.type === 'audio') {
        select(o, f)
        startSound(f)
      } else if (f || key === 'enter') info(o, f)
      else return false
    }
    return true
  }
  function keydown(e) {
    if (e.target.matches('video[controls]') && !['Escape', 'Tab'].includes(e.key)) return true
    const mod = e.ctrlKey || e.metaKey
    const key = e.key.toLowerCase()
    if (mod && !e.altKey && !e.shiftKey && (key === 'k' || key === 'f')) {
      e.preventDefault()
      if (dump.active && !detailsOpen && key === 'f') {
        sidebar(false)
        safeFocus($('tabQuery'))
        $('tabQuery').select()
      } else if (!detailsOpen || $('query'))
        search($('query')?.value || '', key === 'f' && which.startsWith('#') ? which.slice(1) : '')
      return true
    }
    if (detailsOpen) {
      if ($('query') && findKey(e, key, mod)) return true
      if (e.key === 'Escape') {
        e.preventDefault()
        close()
      } else if (e.key === 'Tab') {
        const choices = all('a,button,input,select,video[controls]', dialog).filter(
          (el) => !el.disabled && el.tabIndex >= 0 && el.getClientRects().length,
        )
        const index = choices.indexOf(document.activeElement)
        const next = e.shiftKey ? (index <= 0 ? choices.length - 1 : index - 1) : (index + 1) % choices.length
        e.preventDefault()
        choices[next]?.focus({ preventScroll: true })
      }
      return true
    }
    if (tools.keydown(e)) return true
    if (dump.active && popup.hidden && !frame.classList.contains('side-visible')) return dump.keydown(e)
    if (!popup.hidden) {
      if (e.key === 'Escape') {
        e.preventDefault()
        closePopup(true)
      } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && popup.getAttribute('role') === 'menu') {
        const choices = all('button', popup)
        const i = choices.indexOf(document.activeElement)
        e.preventDefault()
        safeFocus(choices[(choices.length + i + (e.key === 'ArrowUp' ? -1 : 1)) % choices.length])
      }
      return true
    }
    if (mod && !e.altKey) {
      const shortcut = e.shiftKey
        ? {
            p: pinned,
            g: () => {
              const available = viewModes()
              switchLayout(available[(available.indexOf(layout) + 1) % available.length])
            },
            '.': toggleQuiet,
            '>': toggleQuiet,
          }[key]
        : key === '\\'
          ? toggleSide
          : null
      if (shortcut) {
        e.preventDefault()
        if (!e.repeat) shortcut()
        return true
      }
    }
    if (e.target === $('sidebarResize')) return true
    if (e.target.id === 'inspector-note-input') {
      if (e.key === 'Escape') {
        e.preventDefault()
        e.target.value = lookup(pane.id).text
        e.target.blur()
      } else if (mod && e.key === 'Enter') {
        e.preventDefault()
        saveNote(e.target)
      }
      return true
    }
    if (e.target.matches('.tag-row input')) {
      if (e.key === 'Enter') {
        e.preventDefault()
        changeTag(e.target, true)
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        e.target.remove()
      }
      return true
    }
    if (e.key === 'Escape' && frame.classList.contains('side-visible')) {
      sidebar(false)
      return true
    }
    if (layout === 'semantic' && !pane && semantic.keydown(e)) return true
    if (e.target.matches('input,textarea,select')) {
      if (e.key === 'Escape') e.target.blur()
      return true
    }
    if (e.key === 'Escape') {
      if (closeDrawer()) {
        e.preventDefault()
        return true
      }
      if (quiet) {
        toggleQuiet()
        e.preventDefault()
        return true
      }
      if (clearSelection() || library.close()) {
        e.preventDefault()
        return true
      }
      if (selection.open) {
        selection.setOpen(false)
        e.preventDefault()
        return true
      }
      if (active) {
        select(null)
        e.preventDefault()
        return true
      }
    }
    if (
      mod &&
      !e.altKey &&
      !e.shiftKey &&
      key === 'c' &&
      picked.size &&
      getSelection()?.isCollapsed !== false
    ) {
      e.preventDefault()
      if (!e.repeat) selection.copyFiles([...picked])
      return true
    }
    if (!mod && !e.altKey && key === '?') {
      e.preventDefault()
      if (!e.repeat) actions.shortcuts()
      return true
    }
    if (!mod && !e.altKey && feedKey(e, key)) {
      e.preventDefault()
      return true
    }
    if (!mod && !e.altKey && e.shiftKey && key === 's' && !pane) {
      e.preventDefault()
      if (!e.repeat) {
        if (picked.size) selection.keep()
        else if (activeAttachment) selection.keep([activeAttachment])
        else selection.keepPost(toolbarItem())
      }
      return true
    }
    if (!mod && !e.altKey && key === '/') {
      e.preventDefault()
      focusComposer()
      return true
    }
    if (!mod && !e.altKey && key === 'i') {
      e.preventDefault()
      if (!e.repeat) inspectCurrent(true)
      return true
    }
    return false
  }
  initialise(new URLSearchParams(location.search))
  return {
    say,
    tabs: actions.tabdump,
    nearby() {
      const entry = entryFor(files['thru-5.png']) || entryFor(files['qoeur.mp3']) || items[0]
      if (!entry) return say('No saved items.')
      showEntry(entry, entry.files[0])
      actions.around(entry)
    },
    getPictures: pics,
    getMedia: media,
    channelOf(file) {
      const entry = entryFor(file)
      return entry?.channel || ''
    },
    showFile(file) {
      const entry = entryFor(file)
      if (entry) showEntry(entry, file)
    },
    getTracks: () =>
      items
        .filter((o) => o.mine)
        .flatMap((o) => o.files)
        .filter((f) => f.type === 'audio')
        .concat(samples),
    close,
    keydown,
    dispose() {
      signal.abort()
      resize.disconnect()
      keepEnd.disconnect()
      library.dispose()
      tools.discard()
      capture.clear()
      clearTimeout(messageTimer)
      spacePreview.cancel()
      clearTimeout(quietTimer)
    },
  }
})()

const $ = (id) => document.getElementById(id)
const all = (query, where = document) => Array.from(where.querySelectorAll(query))
const clamp = (a, lo = 0, hi = 1) => Math.max(lo, Math.min(hi, a))
const safe = (value) =>
  String(value ?? '').replaceAll(
    /[&<>"']/g,
    (x) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[x],
  )
const icon = (name) => '<svg aria-hidden="true" class="lucide"><use href="#i' + name + '"></use></svg>'
function pixelBudget(quality, minimum) {
  let last = 0,
    sum = 0,
    frames = 0,
    budget = quality
  return (now) => {
    const interval = now - last
    last = now
    if (interval <= 0 || interval > 580) {
      frames = sum = 0
      return budget
    }
    sum += interval
    if (++frames >= 8 || (frames >= 3 && sum > 280)) {
      const avg = sum / frames
      if (avg > 43) budget = Math.max(minimum, Math.round(budget * clamp(33 / avg, 0.23, 0.85)))
      else if (avg < 22) budget = Math.min(quality, Math.round(budget * 1.18))
      frames = sum = 0
    }
    return budget
  }
}
const reduceMotion = (() => {
  const system = matchMedia('(prefers-reduced-motion: reduce)')
  const motion = new EventTarget()
  const buttons = all('[data-motion]')
  const key = 'wzyrm-full-motion'
  let enabled = false
  try {
    enabled = system.matches && sessionStorage.getItem(key) === 'yes'
  } catch {}
  function sync() {
    const reduced = system.matches && !enabled
    for (const button of buttons) {
      button.hidden = !system.matches
      button.textContent = reduced ? 'play motion' : 'reduce motion'
    }
    if (motion.matches === reduced) return
    motion.matches = reduced
    motion.dispatchEvent(new Event('change'))
  }
  function override(value) {
    enabled = value
    try {
      if (enabled) sessionStorage.setItem(key, 'yes')
      else sessionStorage.removeItem(key)
    } catch {}
    sync()
  }
  const reset = () => override(false)
  for (const button of buttons) button.onclick = () => override(!enabled)
  system.addEventListener('change', reset)
  window.addEventListener('pagehide', (e) => {
    if (!e.persisted) system.removeEventListener('change', reset)
  })
  sync()
  return motion
})()
const fileURLs = new Set()
const book = JSON.parse($('payload').textContent)
$('payload').remove()
function own(blob) {
  const url = URL.createObjectURL(blob)
  fileURLs.add(url)
  return url
}
function retire(url) {
  if (fileURLs.delete(url)) URL.revokeObjectURL(url)
}
const files = book.files
for (const file of Object.values(files)) {
  file.type = file.name.endsWith('.mp3') ? 'audio' : file.name.endsWith('.mp4') ? 'video' : 'image'
  file.mime =
    file.type === 'audio'
      ? 'audio/mpeg'
      : file.type + '/' + file.name.split('.').at(-1).toLowerCase().replace(/^jpg$/, 'jpeg')
  file.src = new URL(file.src, document.baseURI).href
  if (file.preview) file.preview = new URL(file.preview, document.baseURI).href
}
const samples = book.playlist.map((k) => files[k])
const artworks = [
  'loom',
  'pinion',
  'scales',
  'ribbon',
  'crush',
  'relay',
  'splinter',
  'suture',
  'burst',
  'vitriol',
  'pupils',
]
  .map((k) => files[k + '.jpg'])
  .concat(files['zone.png'])
for (const f of Object.values(files)) {
  if (f.type === 'image' && !artworks.includes(f)) artworks.push(f)
}
let cover = files['scales.jpg']
$('rearPrint').src = cover.preview || cover.src
function dress(file, openBack = false) {
  cover = file
  $('rearPrint').src = file.src
  $('rearPrint').alt = file.name
  $('edition').textContent =
    file === files['scales.jpg']
      ? '01'
      : artworks.indexOf(file) < 0
        ? 'Custom'
        : String(artworks.filter((f) => f !== files['scales.jpg']).indexOf(file) + 2).padStart(2, '0')
  sculpture?.dress(file === files['scales.jpg'] ? null : file)
  if (openBack) stage?.showCover()
}
$('artwork').onclick = () => seeFile(cover, replica.getPictures())
const sizeOf = (n) =>
  n < 1024 ? n + ' B' : n < 1048576 ? (n / 1024).toFixed(0) + ' KB' : (n / 1048576).toFixed(1) + ' MB'
const fmt = (t) => Math.floor(t / 60) + ':' + String(Math.floor(t % 60)).padStart(2, '0')
function playLabel(btn, playing, title) {
  if (!btn) return
  const label = (playing ? 'Pause ' : 'Play ') + title
  btn.setAttribute('aria-label', label)
  btn.title = label
  if (btn.dataset.live === String(playing)) return
  btn.dataset.live = String(playing)
  btn.innerHTML = icon(playing ? 'Pause' : 'Play')
}
const bands = new Float32Array(16)
const limits = [1, 2, 3, 4, 6, 8, 11, 15, 21, 28, 38, 51, 69, 92, 123, 161, 211]
const player = new Audio()
player.preload = 'metadata'
player.volume = 0.68
player.loop = true
let sound = samples[0],
  running = 0,
  soundFrame = 0,
  analyser,
  ac,
  spectrum,
  soundLevel = 0,
  energy = 0
let sculpture,
  stage,
  replica,
  detailsOpen = false
function bindAudio() {
  if (ac || !window.AudioContext) return
  try {
    ac = new AudioContext()
    const node = ac.createMediaElementSource(player)
    analyser = ac.createAnalyser()
    analyser.fftSize = 512
    analyser.smoothingTimeConstant = 0.42
    analyser.maxDecibels = -14
    spectrum = new Uint8Array(analyser.frequencyBinCount)
    node.connect(analyser)
    analyser.connect(ac.destination)
  } catch {}
}
function pickSound(file) {
  if (sound !== file || !player.getAttribute('src')) {
    sound = file
    player.src = file.src
    player.currentTime = 0
  }
}
function paintSound() {
  const playing = !player.paused
  const pos = player.currentTime || 0
  const total = Number.isFinite(player.duration) ? player.duration : sound.duration || 0
  if (total > 0) sound.duration = total
  const progress = total ? clamp(pos / total) : 0
  all('[data-audio]').forEach((row) => {
    const chosen = row.dataset.audio === sound.src
    const elapsed = chosen ? pos : 0
    const fraction = chosen ? progress : 0
    const play = row.querySelector('.play')
    playLabel(play, playing && chosen, play.dataset.track)
    row.style.setProperty('--played', (fraction * 100).toFixed(2) + '%')
    const slider = row.querySelector('[data-seek]')
    if (slider) {
      slider.value = fraction * 1000
      slider.setAttribute('aria-valuetext', fmt(elapsed))
    }
    const readout = row.querySelector('time')
    if (readout.textContent !== fmt(elapsed)) readout.textContent = fmt(elapsed)
    if (chosen && total > 0) {
      const length = row.querySelector('[data-duration]')
      if (length.textContent !== fmt(total)) length.textContent = fmt(total)
    }
  })
  for (const btn of [$('bPlay'), $('inPlay'), $('infoPlay'), $('zonePlay')])
    playLabel(btn, playing, sound.name)
  if ($('song').textContent !== sound.name) {
    $('song').textContent = sound.name
    $('inSong').textContent = $('infoTrack').textContent = $('zoneTrack').textContent = sound.name
  }
  if (playing && analyser) {
    analyser.getByteFrequencyData(spectrum)
    let sum = 0
    for (let i = 0; i < 60; i++) sum += spectrum[i]
    soundLevel = 0.55 * soundLevel + (0.45 * sum) / (60 * 255)
    for (let lane = 0; lane < bands.length; lane++) {
      let peak = 0
      for (let j = limits[lane]; j < limits[lane + 1]; j++) peak = Math.max(peak, spectrum[j])
      const value = clamp((peak / 255 - 0.12) * 1.24)
      bands[lane] += (value - bands[lane]) * (value > bands[lane] ? 0.9 : 0.3)
    }
    energy = clamp((bands[0] * 0.56 + bands[1] * 0.32 + bands[2] * 0.12) ** 2 * 1.33)
  } else {
    soundLevel = 0
    energy = 0
    bands.fill(0)
  }
  if (stage?.rear) drawScope()
  sculpture?.sound(playing)
}
function soundTick(now = 0) {
  if (now - running >= 32 || now === 0) {
    paintSound()
    running = now
  }
  if (!player.paused) soundFrame = requestAnimationFrame(soundTick)
}
function syncSound() {
  cancelAnimationFrame(soundFrame)
  soundTick()
}
let audioTimer
function audioMessage(message) {
  clearTimeout(audioTimer)
  const el = $('soundNote')
  el.textContent = message
  el.hidden = false
  audioTimer = setTimeout(() => (el.hidden = true), 2300)
}
function startSound(file = sound, force = false) {
  $('soundNote').hidden = true
  if (!force && file === sound && !player.paused) {
    player.pause()
    return
  }
  bindAudio()
  ac?.resume().catch(() => {})
  pickSound(file)
  player.play().catch((e) => {
    if (e.name === 'AbortError' || file !== sound) return
    audioMessage(
      e.name === 'NotAllowedError' ? 'Press play to start the track.' : 'This browser cannot play that file.',
    )
  })
}
function nextSound() {
  const queue = replica.getTracks()
  startSound(queue[(queue.indexOf(sound) + 1) % queue.length], true)
}
function drawScope() {
  const canvas = $('scope'),
    ctx = canvas.getContext('2d')
  const { width: w, height: h } = canvas
  const peaks = sound.peaks || []
  const ratio = (player.currentTime || 0) / (player.duration || sound.duration || 1)
  ctx.clearRect(0, 0, w, h)
  for (let i = 0; i < 95; i++) {
    const n = i / 95
    const k =
      player.paused || !spectrum
        ? peaks[Math.floor(n * peaks.length)] || 0.035
        : spectrum[Math.floor(1 + n * n * 175)] / 255
    const H = Math.max(2, k * h)
    ctx.fillStyle = n <= ratio ? '#ff673b' : '#789cff'
    ctx.fillRect((i * w) / 95, (h - H) / 2, 2.9, H)
  }
}
player.onplay = player.onpause = player.onloadedmetadata = syncSound
player.onended = syncSound
for (const btn of [$('bPlay'), $('inPlay'), $('infoPlay'), $('zonePlay')]) btn.onclick = () => startSound()
$('zoneTrack').onclick =
  $('infoTrack').onclick =
  $('inSong').onclick =
  $('deckSong').onclick =
    () => $('musicPick').click()
$('zoneNext').onclick = $('infoNext').onclick = $('inNext').onclick = $('bNext').onclick = nextSound
$('demoVersion').textContent = '# ' + book.release.tag
import('/assets/releases.js')
  .then(async ({ latestRelease, applyRelease }) => {
    const release = await latestRelease()
    applyRelease(release)
    $('demoVersion').textContent = '# ' + release.tag
  })
  .catch(() => {
    // The bundled release is usable offline.
  })
const downloads = $('downloads')
const downloadRoute = () => location.hash === '#download' || location.hash === '#downloads'
const macCommand = $('macCommand')
const installText = macCommand.textContent
const macStep = $('macStep')
const pasteStep = macStep.textContent
const copyMac = $('copyMac')
let copyTimer
function resetMacCopy() {
  clearTimeout(copyTimer)
  macStep.textContent = pasteStep
  copyMac.textContent = 'copy'
}
copyMac.onclick = async () => {
  clearTimeout(copyTimer)
  try {
    await navigator.clipboard.writeText(installText)
    if (!downloads.open) return
    copyMac.textContent = 'copied'
    macStep.textContent = 'paste in terminal'
    copyTimer = setTimeout(resetMacCopy, 3000)
  } catch {
    if (!downloads.open) return
    window.getSelection()?.selectAllChildren(macCommand)
    copyMac.textContent = 'copy'
    macStep.textContent = 'use copy to finish'
  }
}
all('[data-download]').forEach((trigger) => {
  trigger.onclick = (event) => {
    trigger.focus({ preventScroll: true })
    downloads.showModal()
    event.preventDefault()
  }
})
$('closeDl').onclick = () => downloads.close()
downloads.addEventListener('close', () => {
  resetMacCopy()
  if (downloadRoute()) history.replaceState(null, '', location.pathname + location.search)
})
function routeDownload() {
  if (downloadRoute()) downloads.showModal()
  else if (downloads.open) downloads.close()
}
window.addEventListener('hashchange', routeDownload)
routeDownload()
for (const dialog of all('dialog'))
  dialog.addEventListener('click', (e) => {
    if (e.target !== dialog) return
    const b = dialog.getBoundingClientRect()
    if (e.clientX < b.left || e.clientY < b.top || e.clientX > b.right || e.clientY > b.bottom) dialog.close()
  })
let lightbox = [],
  frameIndex = 0,
  resumeSound = false
function frameAt(index) {
  frameIndex = (index + lightbox.length) % lightbox.length
  const f = lightbox[frameIndex]
  $('frameLabel').textContent = f.name
  const channel = replica.channelOf(f)
  $('frameChannel').hidden = !channel
  $('frameChannel').textContent = channel
  const video = f.type === 'video'
  const clip = $('frameVideo')
  clip.hidden = !video
  $('frameContent').hidden = video
  $('frameUse').hidden = video
  $('frameSave').textContent = video ? 'Save video' : 'Save image'
  if (video) {
    if (!player.paused) {
      resumeSound = true
      player.pause()
    }
    clip.src = f.src
    clip.play().catch(() => {})
  } else {
    stopClip()
    $('frameContent').src = f.src
    $('frameContent').alt = f.name
  }
  const gate = specimens.indexOf(f)
  const room = rooms.find((o) => files[o.key + '.jpg'] === f)
  $('frameDoor').dataset.destination = room?.key || ''
  $('frameDoor').hidden =
    $('zone').open || (!room && f !== files['zone.png'] && f !== files['edges.png'] && gate < 0)
  $('frameDoor').dataset.outside = String(f === files['edges.png'])
  $('frameDoor').dataset.stop = gate < 0 ? 0 : gate + 2
  $('frameSave').download = f.name
  $('frameSave').href = f.src
  $('frameUse').disabled = f === cover
  $('frameUse').textContent = f === cover ? 'On case' : 'Use as cover'
  $('framePrev').hidden = $('frameNext').hidden = lightbox.length === 1
  $('frame').dispatchEvent(new Event('framechange'))
}
function stopClip(resume = true) {
  const clip = $('frameVideo')
  if (!clip.hasAttribute('src')) return
  clip.pause()
  clip.removeAttribute('src')
  clip.load()
  if (resume && resumeSound) startSound(sound, true)
  resumeSound = false
}
$('frame').addEventListener('close', () => {
  if (!$('frame').open) stopClip()
})
function seeFile(file, group = artworks) {
  lightbox = group.includes(file) ? group : [file]
  frameAt(lightbox.indexOf(file))
  $('frame').showModal()
}
function takeFromFrame() {
  const file = lightbox[frameIndex]
  $('frame').close()
  if ($('zone').open) $('zone').close('picked')
  return file
}
$('frameUse').onclick = () => dress(takeFromFrame(), true)
$('frameChannel').onclick = () => stage.showFile(takeFromFrame())
$('frameClose').onclick = () => $('frame').close()
$('framePrev').onclick = () => frameAt(frameIndex - 1)
$('frameNext').onclick = () => frameAt(frameIndex + 1)
$('frame').addEventListener('keydown', (e) => {
  if (e.target === $('frameVideo')) return
  if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    e.preventDefault()
    frameAt(frameIndex + (e.key === 'ArrowLeft' ? -1 : 1))
  }
})
window.addEventListener('pagehide', (event) => {
  resetMacCopy()
  player.pause()
  stopClip(false)
  if (!event.persisted) {
    cancelAnimationFrame(soundFrame)
    clearTimeout(audioTimer)
    sculpture?.dispose()
    stage?.dispose()
    replica?.dispose()
    ac?.close()
    player.removeAttribute('src')
    fileURLs.forEach(retire)
  }
})

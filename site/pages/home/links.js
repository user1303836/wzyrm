const previewLinks = {
  zoomer: 'https://x.com/zoomerfied/status/2132854258035032411',
  geohot: 'https://geohot.github.io//blog/jekyll/update/2026/12/20/its-already-too-late.html',
  kache: 'https://x.com/yacineMTB/status/2135681414938956175',
  flip: 'https://x.com/flipdotmoney/status/2135381031398383658',
  deepseek: 'https://huggingface.co/magnitudedev/DeepSeek-V4.1-Flash-1214-GGUF',
}

const linkMetadata = new Map([
  [
    previewLinks.zoomer,
    {
      title: 'zoomer (@zoomerfied)',
      excerpt: '[ ZOOMER ] Michael Saylor’s Strategy admits they “over-issued $STRC”…',
    },
  ],
  [
    previewLinks.geohot,
    {
      title: 'It’s already too late',
      excerpt:
        'It’s funny seeing the latest round of Anthropic doom propaganda. The future is coming fast, it’s very scary…',
    },
  ],
  [
    previewLinks.kache,
    {
      title: 'kache (@yacineMTB)',
      excerpt: "lmfao they're comparing to neon high instead of xhigh ahahahahhaahhahahahahahahha",
      avatar: 'kache-avatar',
    },
  ],
  [
    previewLinks.flip,
    {
      title: 'Flip (@flipdotmoney)',
      excerpt:
        'Introducing the creator economy for real money games. Create any game imaginable in one prompt. Players use real money to play…',
      avatar: 'flip-avatar',
      image: 'flip',
    },
  ],
  [
    previewLinks.deepseek,
    {
      title: 'magnitudedev/DeepSeek-V4.1-Flash-1214-GGUF · Hugging Face',
      excerpt:
        'Image-Text-to-Text model with 748B parameters. Download, explore files and run it on Hugging Face.',
      image: 'deepseek',
    },
  ],
])

function linkSearch(url) {
  const link = linkMetadata.get(url)
  return link ? link.title + ' ' + link.excerpt : ''
}

function linkPreview(url) {
  const link = linkMetadata.get(url)
  if (!link) return ''
  const { avatar, image, title, excerpt } = link
  const mark = avatar
    ? `<img width="14" height="14" src="${safe(book.linkImages[avatar])}" alt="">`
    : icon('Globe')
  const key = Object.keys(previewLinks).find((k) => previewLinks[k] === url)
  const domain = new URL(url).hostname
  const label = domain === 'x.com' ? 'Show full post' : 'Expand'
  const source = `href="${safe(url)}" target="_blank" rel="noopener noreferrer" aria-label="Open ${safe(domain)} in browser"`
  const thumb = image
    ? `<a class="link-thumb" ${source}><img loading="lazy" src="${safe(book.linkImages[image])}" alt=""></a>`
    : ''
  return `<div class="link-card" data-link-embed="${key}" data-embed-expanded="false">
    <div class="link-header">
      <div class="link-detail">
        <div class="link-source">${mark}${safe(domain)}<a ${source}>${icon('ExternalLink')}</a></div>
        <button class="link-title" data-read="toggle" aria-expanded="false">
          <strong>${safe(title)}</strong><span class="link-excerpt">${safe(excerpt)}</span>
        </button>
        <div class="embed-actions">
          <button data-read="toggle" aria-expanded="false" data-label="${label}">${label}${icon('ChevronDown')}</button>
          <button data-read="copy" hidden>${icon('Copy')}Copy text</button>
        </div>
      </div>
      ${thumb}
    </div>
    <div class="embed-body" hidden></div>
  </div>`
}

const readingCache = new Map()

// Read in an inert template. Only newly created text, formatting and public links enter the preview.
function articleBody(source, key) {
  const template = document.createElement('template')
  template.innerHTML = source
  const root = template.content.querySelector(key === 'geohot' ? '.post-content' : '.model-card-content')
  if (!root) throw Error('Missing article')
  const allowed = new Set(
    'p br hr h2 h3 h4 ul ol li blockquote em strong pre code table thead tbody tr th td a'.split(' '),
  )
  function append(parent, child) {
    if (child.nodeType === Node.TEXT_NODE) {
      parent.append(child.data)
      return
    }
    const tag = child.localName
    if (!tag || ['script', 'style', 'svg', 'button', 'form', 'noscript'].includes(tag)) return
    let target = parent
    if (allowed.has(tag)) {
      target = document.createElement(tag)
      if (tag === 'a') {
        const href = child.getAttribute('href')
        if (!href || href.startsWith('#')) return
        const url = URL.parse(href, previewLinks[key])
        if (url?.protocol === 'https:') {
          target.href = url.href
          target.target = '_blank'
          target.rel = 'noopener noreferrer'
        }
      }
      parent.append(target)
    }
    for (const node of child.childNodes) append(target, node)
    if (target !== parent && !target.textContent.trim() && !['br', 'hr', 'td', 'th'].includes(tag))
      target.remove()
  }
  const fragment = document.createDocumentFragment()
  for (const node of root.childNodes) append(fragment, node)
  if (!fragment.textContent.trim()) throw Error('Empty article')
  return fragment
}

function socialBody(source, key) {
  const { tweet } = JSON.parse(source)
  if (!tweet?.text || !previewLinks[key].endsWith('/' + tweet.id)) throw Error('Missing post')
  const content = document.createDocumentFragment()
  const text = document.createElement('p')
  text.textContent = tweet.text
  content.append(text)
  if (tweet.quote?.text) {
    const quote = document.createElement('blockquote')
    const byline = document.createElement('a')
    byline.href = 'https://x.com/i/status/' + encodeURIComponent(tweet.quote.id)
    byline.target = '_blank'
    byline.rel = 'noopener noreferrer'
    byline.textContent = tweet.quote.author.name + ' (@' + tweet.quote.author.screen_name + ')'
    const body = document.createElement('p')
    body.textContent = tweet.quote.text
    quote.append(byline, body)
    content.append(quote)
  }
  if (key === 'flip') {
    const video = document.createElement('video')
    video.controls = true
    video.playsInline = true
    video.preload = 'none'
    video.poster = book.linkImages.flip
    video.setAttribute('aria-label', linkMetadata.get(previewLinks[key]).title)
    video.src =
      'https://video.twimg.com/amplify_video/2135377823842140160/vid/avc1/1280x720/q4Dt34xno8BT-bZU.mp4?tag=29'
    content.append(video)
  }
  return content
}

async function readPost(key) {
  const response = await fetch('/readings/' + key, {
    credentials: 'omit',
    signal: AbortSignal.timeout(12000),
  })
  if (!response.ok) throw Error('Unavailable')
  const source = await response.text()
  const social = new URL(previewLinks[key]).hostname === 'x.com'
  return social ? socialBody(source, key) : articleBody(source, key)
}

async function expandPost(card) {
  const key = card.dataset.linkEmbed
  const body = card.querySelector('.embed-body')
  const copy = card.querySelector('[data-read=copy]')
  const open = body.hidden
  body.hidden = !open
  card.dataset.embedExpanded = String(open)
  for (const toggle of card.querySelectorAll('[data-read=toggle]')) {
    toggle.setAttribute('aria-expanded', open)
    if (toggle.dataset.label)
      toggle.innerHTML = open ? 'Collapse' + icon('ChevronUp') : toggle.dataset.label + icon('ChevronDown')
  }
  if (!open) {
    body.querySelector('video')?.pause()
    copy.hidden = true
    return
  }
  if (body.dataset.ready) {
    copy.hidden = false
    return
  }
  if (body.hasAttribute('aria-busy')) return
  body.setAttribute('aria-busy', 'true')
  body.textContent = 'Loading…'
  try {
    if (!readingCache.has(key)) readingCache.set(key, readPost(key))
    const content = await readingCache.get(key)
    if (!card.isConnected) return
    body.replaceChildren(content.cloneNode(true))
    body.dataset.ready = 'true'
    copy.hidden = body.hidden
  } catch {
    readingCache.delete(key)
    body.innerHTML = `Couldn’t load the full text. <button data-read="retry">Try again</button> · <a href="${safe(previewLinks[key])}" target="_blank" rel="noopener noreferrer">Open original</a>`
  } finally {
    body.removeAttribute('aria-busy')
  }
}

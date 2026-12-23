const previewLinks = {
  geohot: 'https://geohot.github.io//blog/jekyll/update/2026/12/20/its-already-too-late.html',
  kache: 'https://x.com/yacineMTB/status/2135681414938956175',
  flip: 'https://x.com/flipdotmoney/status/2135381031398383658',
  deepseek: 'https://huggingface.co/magnitudedev/DeepSeek-V4.1-Flash-1214-GGUF',
}

const linkMetadata = new Map([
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
  const thumb = image
    ? `<img class="link-thumb" loading="lazy" src="${safe(book.linkImages[image])}" alt="">`
    : ''
  return `<a class="link-card" data-link-embed href="${safe(url)}" target="_blank" rel="noopener noreferrer">
    <span class="link-detail">
      <span class="link-source">${mark}${safe(new URL(url).hostname)}${icon('ExternalLink')}</span>
      <strong>${safe(title)}</strong>
      <span class="link-excerpt">${safe(excerpt)}</span>
    </span>
    ${thumb}
  </a>`
}

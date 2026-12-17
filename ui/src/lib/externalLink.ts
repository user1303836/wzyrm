export function safeExternalLink(href: string): boolean {
  if (!/^(?:https?:\/\/|mailto:)./i.test(href) || /[\s\x00-\x1f\x7f<>"\\]/.test(href)) return false;
  try {
    const url = new URL(href);
    if (url.protocol !== 'mailto:') return !!url.hostname;
    if (!url.pathname || url.host || url.pathname.startsWith('/') || /%0[0ad]/i.test(url.pathname)) return false;
    for (const [key, value] of url.searchParams) {
      if (!/^(?:to|cc|bcc|subject|body)$/i.test(key) || value.includes('\0')) return false;
      if (key.toLowerCase() !== 'body' && /[\r\n]/.test(value)) return false;
    }
    return true;
  } catch {
    return false;
  }
}

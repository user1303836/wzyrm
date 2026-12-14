export function withCorsParam(url: string): string {
  return appendAssetQueryParam(url, 'cors', '1');
}

export function appendAssetQueryParam(url: string, key: string, value: string): string {
  if (!url || /^(blob:|data:)/i.test(url)) return url;
  const hashIdx = url.indexOf('#');
  const base = hashIdx >= 0 ? url.slice(0, hashIdx) : url;
  const hash = hashIdx >= 0 ? url.slice(hashIdx) : '';
  const sep = base.includes('?') ? '&' : '?';
  return `${base}${sep}${encodeURIComponent(key)}=${encodeURIComponent(value)}${hash}`;
}

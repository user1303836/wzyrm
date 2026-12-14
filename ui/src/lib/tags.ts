export function parseTags(value: string, splitSpaces = false): string[] {
  const tags = value.split(splitSpaces ? /[,\s]+/ : ',')
    .map((tag) => tag.trim().replace(/^#+/, '').trim())
    .filter(Boolean);
  return [...new Set(tags)];
}

export function isTagDelimiter(e: KeyboardEvent): boolean {
  if (e.isComposing || e.defaultPrevented) return false;
  return e.key === 'Enter' || (e.key === ',' && !e.ctrlKey && !e.metaKey && !e.altKey);
}

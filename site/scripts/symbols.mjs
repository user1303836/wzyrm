import { readFileSync } from 'node:fs'

export function symbolStyles() {
  const source = new URL('../../ui/src/lib/theme-contract.json', import.meta.url)
  const { rowTints, tokens } = JSON.parse(readFileSync(source, 'utf8'))
  const values = new Map(tokens.filter((t) => t.group === 'tint').map((t) => [t.name, t.defaults]))
  return ['dark', 'light'].flatMap((theme) =>
    rowTints.map((id) => {
      const selector = theme === 'light' ? '#app-bezel.light' : '#app-bezel'
      const declarations = ['bg', 'bg-hover', 'bg-active', 'ink', 'swatch'].map(
        (key) => `--row-${key}:${values.get(`--tint-${id}-${key}`)[theme]}`,
      )
      return `${selector} [data-row-tint="${id}"]{${declarations.join(';')}}`
    }),
  ).join('\n')
}

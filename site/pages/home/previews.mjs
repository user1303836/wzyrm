import { execFileSync } from 'node:child_process'
import { mkdirSync, readdirSync, statSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

process.chdir(fileURLToPath(new URL('.', import.meta.url)))
mkdirSync('previews', { recursive: true })
const sizes = {},
  originals = {}
// Preserve the files byte for byte. Only waveform analysis runs through a mono downmix.
function waveform(input) {
  const rate = 12000
  const pcm = execFileSync(
    'ffmpeg',
    ['-v', 'error', '-i', input, '-map', '0:a:0', '-ac', '1', '-ar', String(rate), '-f', 's16le', 'pipe:1'],
    { maxBuffer: 16 * 1024 * 1024 },
  )
  const length = pcm.length / 2
  const peaks = Array.from({ length: 158 }, (_, i) => {
    const first = Math.floor(i * length / 158)
    const last = Math.floor((i+1)*length/158)
    const span = last-first, window = Math.min(span, 576)
    const start = first + Math.floor((span-window)*.5)
    let energy=0, transient=0
    for(let n=first;n<last;n++){
      const v=pcm.readInt16LE(n*2)
      energy+=v*v
      if(n>=start&&n<start+window)transient+=v*v
    }
    return .34*Math.sqrt(energy/Math.max(1,span))+.66*Math.sqrt(transient/Math.max(1,window))
  })
  const top = Math.max(1, ...peaks)
  return { duration: length / rate, peaks: peaks.map((x) => +(x / top).toFixed(5)) }
}
for (const folder of ['media', 'chamber']) {
  for (const name of readdirSync(folder)) {
    if (/\.mp3$/i.test(name)) {
      originals[name] = waveform(folder + '/' + name)
      continue
    }
    if (!/\.(jpe?g|png|webp|mp4)$/i.test(name)) continue
    const input = folder + '/' + name
    const output = 'previews/' + name + '.jpg'
    const video = name.endsWith('.mp4')
    const original = statSync(input)
    const small = !video && original.size < 240000
    if (!small && !(statSync(output, { throwIfNoEntry: false })?.mtimeMs >= original.mtimeMs)) {
      execFileSync('ffmpeg', [
        '-v',
        'error',
        '-y',
        ...(video ? ['-ss', '0.18'] : []),
        '-i',
        input,
        '-map',
        '0:v:0',
        '-frames:v',
        '1',
        '-vf',
        'scale=576:576:force_original_aspect_ratio=decrease',
        '-q:v',
        '3',
        '-map_metadata',
        '-1',
        output,
      ])
      if (!statSync(output).size) throw Error('Missing preview for ' + name)
    }
    const shape = execFileSync(
      'ffprobe',
      [
        '-v',
        'error',
        '-select_streams',
        'v:0',
        '-show_entries',
        'stream=width,height',
        '-of',
        'csv=p=0',
        small ? input : output,
      ],
      { encoding: 'utf8' },
    )
    sizes[name] = shape.trim().split(',').slice(0, 2).map(Number)
    const data = JSON.parse(
      execFileSync(
        'ffprobe',
        [
          '-v',
          'error',
          '-select_streams',
          'v:0',
          '-show_entries',
          'stream=width,height,duration,codec_name,avg_frame_rate:stream_side_data=rotation',
          '-of',
          'json',
          input,
        ],
        { encoding: 'utf8' },
      ),
    ).streams[0]
    const dimensions = [data.width, data.height]
    if (Math.abs(data.side_data_list?.[0]?.rotation) % 180 === 90) dimensions.reverse()
    originals[name] = { dimensions }
    if (video) {
      const [frames, base] = data.avg_frame_rate.split('/').map(Number)
      Object.assign(originals[name], {
        duration: Number(data.duration),
        codec: data.codec_name,
        frameRate: Math.round((frames / base) * 100) / 100,
      })
    }
  }
}
writeFileSync('previews/sizes.json', JSON.stringify(sizes))
writeFileSync('previews/originals.json', JSON.stringify(originals))

// Sample a short window per column so a long uncompressed mix stays on disk.
async function wavePeaks(source, live) {
  const whole = source.size <= 2 * 1024 * 1024
  const head = new DataView(await (whole ? source : source.slice(0, 65536)).arrayBuffer())
  if (head.byteLength < 44 || head.getUint32(0) !== 0x52494646 || head.getUint32(8) !== 0x57415645) return
  let format, channels, rate, block, bits, offset, length
  for (let i = 12; i + 8 <= head.byteLength;) {
    const id = head.getUint32(i),
      size = head.getUint32(i + 4, true)
    i += 8
    if (id === 0x666d7420 && size >= 16 && i + 16 <= head.byteLength) {
      format = head.getUint16(i, true)
      channels = head.getUint16(i + 2, true)
      rate = head.getUint32(i + 4, true)
      block = head.getUint16(i + 12, true)
      bits = head.getUint16(i + 14, true)
      if (format === 65534 && size >= 40 && i + 40 <= head.byteLength) format = head.getUint16(i + 24, true)
    } else if (id === 0x64617461) {
      offset = i
      length = Math.min(size, source.size - offset)
      break
    }
    i += size + (size % 2)
  }
  if (
    !length ||
    !rate ||
    !block ||
    !channels ||
    channels > 16 ||
    ![8, 16, 24, 32].includes(bits) ||
    channels * bits !== block * 8 ||
    !(format === 1 || (format === 3 && bits === 32))
  )
    return
  const n = Math.floor(length / block)
  if (n < 158) return
  const step = bits / 8
  const bucket = Array(158).fill(0)
  const windowSize = Math.min(1024, Math.floor(n / bucket.length))
  function read(x) {
    const first = offset + Math.floor(((n - windowSize) * x) / (bucket.length - 1)) * block
    const size = windowSize * block
    if (whole) return new DataView(head.buffer, first, size)
    return source
      .slice(first, first + size)
      .arrayBuffer()
      .then((buffer) => new DataView(buffer))
  }
  function peakOf(values) {
    let peak = 0
    for (let j = 0; j + step <= values.byteLength; j += step) {
      let a = 0
      if (format === 3) a = values.getFloat32(j, true)
      else if (bits === 8) a = (values.getUint8(j) - 128) / 128
      else if (bits === 16) a = values.getInt16(j, true) / 32768
      else if (bits === 24) a = ((values.getInt8(j + 2) << 16) | values.getUint16(j, true)) / 8388608
      else a = values.getInt32(j, true) / 2147483648
      if (Number.isFinite(a)) peak = Math.max(peak, Math.min(1, Math.abs(a)))
    }
    return peak
  }
  const batch = whole ? bucket.length : 32
  for (let i = 0; i < bucket.length; i += batch) {
    if (!live()) return
    const columns = Array.from({ length: Math.min(batch, bucket.length - i) }, (_, j) => read(i + j))
    const views = whole ? columns : await Promise.all(columns)
    for (const [j, view] of views.entries()) bucket[i + j] = peakOf(view)
  }
  const max = Math.max(0.001, ...bucket)
  return { duration: n / rate, peaks: bucket.map((a) => (a / max) ** 0.71) }
}

// A slide is a solid with a pair of contact prints and a perforated metal edge.
const printVertex = `
  varying vec2 film;
  varying vec3 ray,face;
  void main(){
    vec4 p=modelViewMatrix*vec4(position,1.);
    film=uv;
    ray=p.xyz;
    face=normal;
    gl_Position=projectionMatrix*p;
  }`
const printFragment = `
  varying vec2 film;
  varying vec3 ray,face;
  uniform sampler2D print;
  uniform float visibleLight,ready,movie,light,ratio,when;
  void main(){
    vec2 uv=film;
    if(face.z<0.)uv.x=1.-uv.x;
    vec2 p=uv-.5;
    vec2 margin=vec2(.015/ratio,.052);
    vec2 mil=.5-abs(p);
    bool edge=abs(face.z)<.5;
    float v=uv.x*.74+uv.y+.46*sin(when*.9)+ray.x*.036+.018*ray.y;
    float sheen=pow(abs(sin(v*3.1)),17.);
    float band=pow(abs(cos(v*7.4)),27.);
    vec3 chrome=vec3(.086,.09,.12)+(.16+sheen)*vec3(.78,.87,.96)+band;
    if(!edge && mil.y<.038 && mil.y>.014 && mil.x>margin.x && abs(fract(uv.x*17.)-.5)<.24)discard;
    vec3 col=chrome;
    if(!edge && mil.y>margin.y && mil.x>margin.x){
      vec2 q=p/(1.-2.*margin)+.5;
      col=texture2D(print,q).rgb*ready;
      col+=vec3(.23,.46,1.)*pow(abs(sin(v*.66)),16.)*.15*(1.-light);
      if(movie>.5){
        vec2 d=(q-.5)*vec2(ratio,1.);
        float r=length(d);
        if(r<.13) col*=.25;
        if(abs(r-.13)<.004 || (d.x>-.033 && d.x<.069 && abs(d.y)<(.069-d.x)*.71)) col=vec3(1.);
      }
      if(mil.y<margin.y+.004||mil.x<margin.x+.003)col=vec3(.005,.008,.014);
    }
    if(!edge && mil.y<=.014 && uv.y>.5 && abs(uv.x-.08)<.058)col=vec3(1.3,.12,.03);
    gl_FragColor=vec4(col*visibleLight*(.52+.48*light),1.);
  }`

function memoryWheel(iris, live, invalidate) {
  const world = new T.Scene(),
    camera = new T.PerspectiveCamera(52, 1, 0.03, 400)
  const picker = new T.Raycaster(),
    loader = new T.TextureLoader()
  const box = new T.BoxGeometry(1, 1, 1)
  const fade = { value: 0 }
  const blades = iris.children.slice(1).map(({ geometry, material }, i) => {
    const mirror = new T.ShaderMaterial({
      uniforms: { ...material.uniforms, opening: fade, closeness: { value: 0.7 } },
      vertexShader: outsideVertex,
      fragmentShader: outsideFragment,
      side: T.DoubleSide,
    })
    const shell = new T.Mesh(geometry, mirror)
    shell.scale.setScalar(i ? 4.8 : 3.85)
    shell.position.z = i ? -117 : -96
    world.add(shell)
    return shell
  })
  let collection,
    plates = []
  function print(file, i) {
    const ink = {
      print: { value: null },
      ratio: { value: 1.6 },
      movie: { value: Number(file.type === 'video') },
      ready: { value: 0 },
      light: { value: 1 },
      visibleLight: fade,
      when: live.when,
    }
    const panel = new T.Mesh(
      box,
      new T.ShaderMaterial({ uniforms: ink, vertexShader: printVertex, fragmentShader: printFragment }),
    )
    panel.name = file.name
    panel.userData.index = i
    world.add(panel)
    function ready(texture) {
      const { width, height } = texture.image
      ink.ratio.value = width / height
      const ratio = 768 / Math.max(width, height)
      if (ratio < 1) {
        const thumb = document.createElement('canvas')
        thumb.width = Math.max(1, Math.round(width * ratio))
        thumb.height = Math.max(1, Math.round(height * ratio))
        thumb.getContext('2d').drawImage(texture.image, 0, 0, thumb.width, thumb.height)
        texture.image = thumb
        texture.needsUpdate = true
      }
      ink.print.value = texture
      ink.ready.value = 1
      invalidate()
    }
    if (!file.preview && ink.movie.value) {
      const clip = document.createElement('video')
      clip.playsInline = clip.muted = true
      clip.preload = 'auto'
      clip.onloadedmetadata = () => {
        if (Number.isFinite(clip.duration)) clip.currentTime = Math.min(0.18, clip.duration * 0.35)
      }
      clip.onseeked = () => {
        if (!panel.parent || !clip.videoWidth) return
        const frame = document.createElement('canvas')
        const scale = 640 / Math.max(clip.videoWidth, clip.videoHeight)
        frame.width = Math.max(1, Math.round(clip.videoWidth * scale))
        frame.height = Math.max(1, Math.round(clip.videoHeight * scale))
        frame.getContext('2d').drawImage(clip, 0, 0, frame.width, frame.height)
        ready(new T.CanvasTexture(frame))
        clip.removeAttribute('src')
      }
      clip.src = file.src
      clip.load()
      panel.userData.clip = clip
    } else {
      ink.print.value = loader.load(file.preview || file.src, (tex) => {
        if (panel.parent) ready(tex)
      })
    }
    return panel
  }
  function clear() {
    for (const plate of plates) {
      const clip = plate.userData.clip
      if (clip) {
        clip.onloadedmetadata = clip.onseeked = null
        clip.removeAttribute('src')
        clip.load()
      }
      world.remove(plate)
      plate.material.uniforms.print.value?.dispose()
      plate.material.dispose()
    }
    collection = null
    plates = []
  }
  function draw(state, renderer, wide) {
    if (collection !== state.collection) {
      clear()
      collection = state.collection
      plates = collection.map(print)
    }
    const { slide, pupil, x, y, wire } = state
    const time = live.when.value,
      beat = live.voltage.value
    const s = clamp((pupil - 0.48) / 0.52)
    const approach = 1 - s
    fade.value = clamp(s * 3.6)
    camera.aspect = wide
    camera.updateProjectionMatrix()
    camera.position.set(x * 0.88, y * 0.65, 86 * approach * approach)
    camera.rotation.set(0, 0, 0.47 * approach - 0.018 * x)
    for (const [j, b] of blades.entries()) {
      b.rotation.z = (j ? -0.91 : 0.54) * approach + 0.042 * slide
      b.rotation.y = (j ? 0.19 : -0.19) + x * 0.12
      b.position.x = 5.4 * Math.sin(0.37 * time + Math.PI * j)
      b.material.wireframe = wire
    }
    const portrait = wide < 0.97
    const count = plates.length
    for (const plate of plates) {
      const i = plate.userData.index
      const j = i - slide - Math.round((i - slide) / count) * count
      const k = Math.abs(j)
      const focus = 1 - clamp(k)
      const reach = Math.sign(j) * (1 - focus * focus)
      const angle =
        0.24 + (k - 1) * 0.508 + 0.047 * slide + 0.092 * Math.sin(0.43 * time) + (portrait ? 1.57 : 0)
      const depth = 20 + 3.56 * k
      const arm = 1 - 0.59 * clamp((k - 4) / 16)
      const rx = Math.min(0.72, wide * 0.363)
      const ry = portrait ? 0.332 : 0.368
      const u = Math.cos(angle) * rx * arm * reach
      const v = Math.sin(angle) * ry * arm * reach
      const size = 0.286 / (1 + 0.091 * k) + 0.315 * focus * focus
      const aspect = plate.material.uniforms.ratio.value
      const height = Math.min(size, Math.min(size * 1.24, wide * (0.56 + 0.24 * focus)) / aspect)
      const scale = height * depth * (0.98 + 0.029 * (beat + 0.5 * Math.sin(i + time)))
      plate.scale.set(scale * aspect * 1.03, scale * 1.106, scale * 0.022)
      plate.position.set(u * depth - x * k * 0.11, v * depth - y * k * 0.08, -depth)
      plate.rotation.set(
        0.14 * y + 0.37 * reach * Math.sin(angle),
        -0.15 * x - 0.5 * reach * Math.cos(angle),
        (0.15 * ((i % 3) - 1) - 0.25 * Math.sin(angle * 2)) * reach - 0.034 * Math.cos(time + 1.3 * i),
        'YXZ',
      )
      plate.material.uniforms.light.value = clamp(1 - k * 0.064, 0.05, 1)
    }
    renderer.render(world, camera)
  }
  return {
    draw,
    clear,
    hit(x, y) {
      picker.setFromCamera(new T.Vector2(x, y), camera)
      return picker.intersectObjects(plates, false)[0]?.object.userData.index ?? -1
    },
    dispose() {
      clear()
      box.dispose()
      for (const mesh of blades) mesh.material.dispose()
    },
  }
}

const roomVertex = `
  attribute vec2 alloy,mill;
  varying vec2 toolUV;
  attribute vec3 rim;
  varying vec2 finish;
  varying vec3 extent, anchor, world, normalWorld;
  uniform float clock,flux,mirror;
  uniform int wing;
  void main(){
    vec3 p=position;
    vec3 n=normal;
    anchor=position;
    toolUV=mill;
    finish=alloy;
    extent=rim;
    if(mirror>.5){
      float h=p.y+1.72;
      float wave=sin(p.z*17.3+clock*2.1)+.59*sin(29.12*p.x+9.7*p.z-clock*2.7);
      p.x+=min(h,.9)*.016*wave;
      p.z+=min(h,1.)*.019*wave;
      n.x+=.04*wave;
    }
    vec4 w=modelMatrix*vec4(p,1.);
    normalWorld=mat3(modelMatrix)*n;
    world=w.xyz;
    gl_Position=projectionMatrix*viewMatrix*w;
  }
`
const roomFragment = `
  varying vec2 finish;
  varying vec3 extent,anchor,world,normalWorld;
  uniform sampler2D habitat;
  uniform float clock,flux,mirror,wire,progress;
  uniform vec3 lamp;
  uniform int wing;
  #define MACHINED
  varying vec2 toolUV;
  ${layeredMetal}
  float cut(float x,float place,float wide) {return 1.-smoothstep(.0,wide,abs(x-place));}
  void main(){
    if(section.w>0.&&covered(world))discard;
    vec3 delta=cameraPosition-world;
    float reach=length(delta);
    float seed=finish.y;
    int k=int(finish.x+.5);
    if(wire>.5) {
      vec3 tint=wing==0?vec3(.39,.96,.18):wing==1?vec3(1.,.119,.026):
              wing==2?vec3(.04,.29,1.):vec3(.13,.68,1.);
      vec3 line=mix(tint,vec3(.96,.98,1.),step(.79,seed));
      gl_FragColor=vec4(line*(.4+.6*seed)*(mirror>.5?.41:1.)*(1.-smoothstep(3.,34.,reach)),1.);
      return;
    }
    vec3 v=delta/reach;
    vec3 n=normalize(normalWorld);
    float facing=abs(dot(v,n));
    float edge=fifth(1.-min(1.,facing));
    float trim=min(min(extent.x,1.-extent.x),min(extent.y,1.-extent.y));
    trim=min(trim,extent.z);
    vec2 frameUV=.5+anchor.xy/(max(.58,-anchor.z)*vec2(2.68,1.24));
    vec2 sampleAt=foldMap(frameUV);
    vec3 plate=texture2D(habitat,sampleAt).rgb;
    float near=1.-smoothstep(.3,6.,reach);
    float unlocked=max(.67*smoothstep(.013,.89,abs(progress)),max(near,magnification));
    float interior=smoothstep(.0,.14,-anchor.z);
    float mate=1.-unlocked*.93;
    float raw=finish.x;
    if(k==11)raw=seed>.86?14.:seed>.467?1.:.0;
    if(wing==0&&k==11)raw=seed>.62?8.:1.;
    vec3 c=finishLayer(habitat,world,n,v,raw,seed,trim,clock,flux);
    if(k==11){
      vec3 broken=texture2D(habitat,foldMap(frameUV*2.83+seed)).rgb;
      vec3 base=c*(.39+.62*broken)+broken*broken*.39;
      c=mix(base,plate,.88*mate*interior);
    } else if(k==8||k==7){
      vec3 p=mix(c,plate,.72*mate*interior);
      c=p*(.123+.79*interior)+edge*vec3(.147,.235,.11);
    } else if(k==4){
      float rim=cut(trim,.008,.02);
      float line=cut(trim,.032,.0025);
      float core=softbox(length(anchor.xy-vec2(2.53,-.26)),.51,.24);
      c=vec3(.48+.45*seed,.006,.034)+vec3(.38,.063,.013)*core;
      c+=vec3(.54,.082,.035)*(rim+line)+(.127+.38*edge)*c;
    } else if(k==12) {
      vec2 uv=anchor.xz;
      float wave=sin(47.2*uv.y+.71*sin(4.1*uv.x+clock)+clock*1.7);
      wave+=.43*sin(76.7*uv.y+3.*sin(3.2*uv.x+2.1*clock));
      vec3 reflection=texture2D(habitat,foldMap(sampleAt+vec2(.009,.016)*wave)).rgb;
      float a=clamp(.13+.21*wave+.61*edge,.026,.77);
      gl_FragColor=vec4(.89*reflection+.137*c,fineFinish<.1?.97:a);
      return;
    } else if(k==10&&wing==3){
      vec3 prism=pow(.5+.5*cos(vec3(.2,2.4,4.8)+seed*18.+facing*2.3+clock*.087),vec3(2.8));
      c=mix(c*.85,.49*plate+.64*prism,.63)+c*prism;
    } else if(k!=9&&k!=17){
      float hint=k==5?.45:k==1?.058:.14;
      c=mix(c,plate,hint*mate);
    }
    if(wing==1) {
      if(k==4||k==9){
        c.r+=.07;
      }else{
        vec3 beam=anchor-vec3(2.62,-.63,-14.74);
        float light=2.6/max(1.,dot(beam,beam));
        c+=vec3(.71,.001,.0)*light;
        if(anchor.y<-2.41) c+=vec3(.33,.004,.009)*cut(beam.x,.0,1.8)*cut(beam.z,1.5,10.3);
      }
      if(magnification<.2&&fineFinish>.1){
        vec3 ray=lamp-cameraPosition;
        float distanceToLamp=max(.1,length(ray));
        vec3 diff=v+ray/distanceToLamp;
        float r=dot(diff,diff);
        if(r<.046) {
          vec2 d=diff.xy;
          float hot= .59/(.63+r*13022.);
          float spill= .21/(1.+r*729.);
          float crosshair=.23/(1.+d.x*d.x*350000.+d.y*d.y*43.)
                        +.28/(1.+d.y*d.y*1138000.+d.x*d.x*289.);
          float exposure=smoothstep(-3.,-.1,reach-distanceToLamp+.3)*(1.-smoothstep(.01,.046,r));
          c+=vec3(1.,.948,.786)*(hot+spill+crosshair)*exposure*(1.+.32*flux);
        }
      }
    }
    if(wing==2&&k==1)c*=vec3(.78,.78,.87);
    if(wing==3&&k!=12){
      float port=smoothstep(3.92,10.4,anchor.x)*(.69+abs(n.x)*.51);
      c=c*vec3(.94,1.,1.06)+vec3(.92,.96,1.)*port*(.087+.94*plate.r)*(.23+.77*mate);
    }
    if(wing==0 && (k==7 || k==8)){
      vec3 sun=vec3(1.,.95,.77)*max(0.,.83*n.y+.64*n.z);
      c+=.23*sun*c*c;
    }
    c=max(vec3(0.),1.124*c-.055);
    if(mirror>.5)c*=vec3(.604,.689,.78);
    float fog=1.-.9*smoothstep(25.,55.,reach);
    gl_FragColor=vec4(c*fog,1.);
  }
`

function roomFoundry(deliver) {
  const pending = new Set()
  let worker,
    disposed = false
  function cast() {
    self.onmessage = ({ data: id }) => {
      const { shapes, bays } = buildRoom(id)
      const transfer = []
      const records = shapes.map((g) => {
        const index = g.index.array
        const buffers = {}
        transfer.push(index.buffer)
        for (const [key, a] of Object.entries(g.attributes)) {
          buffers[key] = a.array
          transfer.push(a.array.buffer)
        }
        return { name: g.name, index, buffers }
      })
      self.postMessage({ id, bays, records }, transfer)
    }
  }
  function receive({ data: { id, bays, records } }) {
    if (disposed || !pending.delete(id)) return
    const shapes = records.map(({ name, index, buffers }) => {
      const shape = new T.BufferGeometry()
      shape.name = name
      shape.setIndex(new T.BufferAttribute(index, 1))
      for (const [key, buffer] of Object.entries(buffers)) {
        shape.setAttribute(
          key,
          new T.BufferAttribute(buffer, key === 'alloy' || key === 'mill' ? 2 : 3, key === 'rim'),
        )
      }
      shape.computeBoundingSphere()
      return shape
    })
    deliver(id, { shapes, bays })
  }
  function inline(id) {
    if (!disposed && pending.delete(id)) deliver(id, buildRoom(id))
  }
  function recover() {
    worker?.terminate()
    worker = null
    for (const id of pending) inline(id)
  }
  function spin() {
    const body = [
      'self.window=self; importScripts(' + JSON.stringify($('foundry').src) + ');\n',
      '\nconst T=window.__sculpt, tau=2*Math.PI, v3=',
      v3.toString(),
      ', point=',
      point.toString(),
      ', bez=',
      bez.toString(),
      ', floodLevel=',
      String(floodLevel),
      ';\n',
      chamberRandom.toString(),
      '\n',
      ironwork.toString(),
      '\n',
      buildRoom.toString(),
      '\n(',
      cast.toString(),
      ')()',
    ]
    const src = URL.createObjectURL(new Blob(body, { type: 'text/javascript' }))
    try {
      worker = new Worker(src)
      worker.onmessage = receive
      worker.onerror = (e) => {
        e.preventDefault()
        recover()
      }
    } catch {
      recover()
    } finally {
      URL.revokeObjectURL(src)
    }
  }
  return {
    prepare(id) {
      if (disposed || pending.has(id)) return
      if (worker === undefined) spin()
      pending.add(id)
      if (worker) worker.postMessage(id)
      else inline(id)
    },
    dispose() {
      disposed = true
      worker?.terminate()
      pending.clear()
    },
  }
}

function passageSet(renderer, atlas, maps, scope, invalidate) {
  const scene = new T.Scene()
  const camera = new T.PerspectiveCamera(62, 1, 0.021, 85)
  const limited = matchMedia('(pointer:coarse)').matches || navigator.deviceMemory < 5
  const collection = new Map()
  const foundry = roomFoundry(install)
  let disposed = false
  function sample(item, full) {
    const file = files[rooms[item.id].key + '.jpg']
    const img = new Image()
    item.full = full
    img.decoding = 'async'
    item.request = img
    img.onload = () => {
      if (disposed || item.request !== img) return
      const max = full && limited ? 1792 : Math.min(3376, renderer.capabilities.maxTextureSize)
      let source = img
      if (img.width > max) {
        source = document.createElement('canvas')
        source.width = max
        source.height = Math.round((max * img.height) / img.width)
        source.getContext('2d', { alpha: false }).drawImage(img, 0, 0, source.width, source.height)
      }
      const texture = new T.CanvasTexture(source)
      texture.anisotropy = limited ? 1 : 2
      if (item.habitat.value !== atlas) item.habitat.value.dispose()
      item.habitat.value = texture
      item.request = null
      invalidate()
    }
    img.src = full ? file.src : file.preview || file.src
  }
  function prepare(id, full) {
    if (!collection.has(id)) {
      const obj = new T.Group()
      obj.name = rooms[id].name
      scene.add(obj)
      const item = { id, obj, habitat: { value: atlas }, bays: [], meshes: [], materials: [] }
      collection.set(id, item)
      sample(item, full)
      foundry.prepare(id)
    } else if (full && !collection.get(id).full) sample(collection.get(id), true)
  }
  function install(id, { shapes, bays }) {
    if (disposed || !collection.has(id)) return
    const item = collection.get(id)
    item.bays = bays.map(({ matrix, type }) => ({ base: new T.Matrix4().fromArray(matrix), type }))
    const uniforms = {
      ...maps,
      habitat: item.habitat,
      clock: { value: 0 },
      flux: { value: 0 },
      wire: { value: 0 },
      wing: { value: id },
      lamp: { value: v3() },
      progress: { value: 0 },
    }
    item.uniforms = uniforms
    function material(reflect = false, water = false) {
      const mat = new T.ShaderMaterial({
        side: T.DoubleSide,
        vertexShader: roomVertex,
        fragmentShader: roomFragment,
        transparent: water,
        depthWrite: !water,
        uniforms: { ...uniforms, mirror: { value: Number(reflect) } },
      })
      if (water) mat.forceSinglePass = true
      item.materials.push(mat)
      return mat
    }
    const base = material()
    const mirror = id === 3 ? material(true) : null
    for (const shape of shapes) {
      const water = shape.name === 'Sluice'
      const mesh = new T.Mesh(shape, water ? material(false, true) : base)
      mesh.name = shape.name
      mesh.renderOrder = shape === shapes[0] ? 8 : shape === shapes.at(-1) ? 1 : 4
      mesh.userData.distant = ['Sepals', 'Diode', 'Sounding', 'Chroma', 'Reservoir'].includes(shape.name)
      mesh.userData.passage = shape.name === 'Coupling'
      item.obj.add(mesh)
      item.meshes.push(mesh)
      if (mirror && !water) {
        const reflection = new T.Mesh(shape, mirror)
        reflection.name = shape.name + ' / reflection'
        reflection.position.y = 2 * floodLevel
        reflection.scale.y = -1
        reflection.renderOrder = mesh.renderOrder + 1
        reflection.userData.passage = mesh.userData.passage
        reflection.userData.distant = mesh.userData.distant
        item.obj.add(reflection)
      }
    }
    invalidate()
  }
  function animate(item, phase, clock, life, flux, state) {
    const { id, obj, meshes, uniforms } = item
    obj.position.z = phase * roomSpan
    for (const m of item.materials) m.wireframe = state.wire
    uniforms.clock.value = clock
    uniforms.flux.value = flux
    uniforms.wire.value = Number(state.wire)
    uniforms.progress.value = phase
    const twist = life * 0.067 * Math.sin(clock * 0.57)
    if (id === 0) {
      const bud = meshes[3]
      const open = clamp((phase - 0.062) / 0.205)
      const k = open * open * (3 - 2 * open)
      bud.rotation.z = twist + 0.68 * k + 0.08 * flux
      bud.position.set(-3.7 * k, 0.28 * k, -k * 0.41 + twist * 1.3)
      bud.rotation.x = 0.34 * k
      bud.scale.setScalar(1 + flux * 0.063)
      meshes[2].rotation.z = -twist * 0.49
    } else if (id === 1) {
      meshes[3].position.y = 0.068 * life * Math.sin(clock * 0.77) + flux * 0.09
      uniforms.lamp.value.set(2.15, 2.41, -14.54).add(obj.position).add(meshes[3].position)
    } else if (id === 2) {
      meshes[1].rotation.z = clock * 0.083
      meshes[2].rotation.z = -clock * 0.046 - flux * 0.05
      meshes[3].rotation.z = clock * 0.063 + twist + flux * 0.083
    }
  }
  function draw(state, wide) {
    const { time, run, x, y, swivel } = state
    const current = roomAt(run)
    const life = reduceMotion.matches ? 0 : 1
    const clock = time * life,
      flux = life * scope.heldEnergy
    const at = Math.floor(run),
      s = run - at
    prepare(current, true)
    if (!collection.get(current).uniforms) return false
    if (s > 0.08 || Math.abs(swivel) > 0.38) prepare(roomAt(at), s < 0.66)
    prepare(roomAt(at + 1), s > 0.34)
    if (state.room !== current) prepare(state.room, false)
    const behind = Math.abs(swivel) > 0.59
    if (behind) prepare(roomAt(at - 1), false)
    const shelters = []
    for (const [id, item] of collection) {
      const phase = run - id - rooms.length * Math.round((run - id) / rooms.length)
      const distance = Math.abs(phase)
      if (item.full && distance > (limited ? 0.78 : 1.29)) sample(item, false)
      item.obj.visible = !!item.uniforms && phase >= -1.065 && phase < (behind ? 1.58 : 1.09)
      if (!item.obj.visible) continue
      animate(item, phase, clock, life, flux, state)
      for (const m of item.obj.children) {
        if (maps.fineFinish.value < 0.1 && m.name.endsWith(' / reflection') && !state.wire) {
          m.visible = false
          continue
        }
        m.visible =
          state.wire ||
          ((phase > -0.47 || m.userData.distant) &&
            (phase < 0.92 || m.userData.passage || behind || scope.active) &&
            (phase < 1.09 || behind))
      }
      if (distance < 1.015) shelters.push(item)
    }
    const q = clamp(1.21 / wide, 1, 1.68)
    camera.aspect = wide
    camera.fov = (2 * Math.atan(0.624 * q)) / rad
    camera.near = 0.017
    camera.far = 85
    camera.updateProjectionMatrix()
    const bank = Math.sin(s * Math.PI)
    const pitch = 0.021 * Math.sin(run * 4 * Math.PI)
    const roll = (roomAt(at) === 2 ? 0.52 : 0.145) * bank * Math.sin(s * 5.21)
    camera.position.set(
      0.58 * x + 0.45 * Math.sin(tau * run) + life * 0.074 * Math.sin(0.64 * clock),
      0.27 * y + 0.147 * Math.sin(run * tau * 2) + life * 0.052 * Math.sin(0.44 * clock),
      0.16 * life * Math.cos(0.43 * clock) + 0.23 * flux,
    )
    camera.rotation.set(0.041 * y + pitch, -0.064 * x + swivel, roll - x * 0.027, 'YXZ')
    scope.render(scene, camera, state, collection.get(current).habitat.value, shelters, rooms[current].tint)
    return true
  }
  function dispose() {
    disposed = true
    foundry.dispose()
    for (const item of collection.values()) {
      if (item.request) item.request.onload = null
      if (item.habitat.value !== atlas) item.habitat.value.dispose()
      for (const m of item.materials) m.dispose()
      for (const mesh of item.meshes) mesh.geometry.dispose()
      scene.remove(item.obj)
    }
    collection.clear()
  }
  return { draw, dispose }
}

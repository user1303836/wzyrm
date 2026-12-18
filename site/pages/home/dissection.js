const organs = ['head', 'flight', 'armour', 'rudder', 'wire', 'core', 'horns']
const positions = [
  [2.29, 1.53, 0.98],
  [-0.82, 2.16, 0.07],
  [-1.72, 0.29, 0.14],
  [-1.48, -2.18, 0.32],
  [2.47, -1.3, -0.23],
  [1.44, -1.35, 0.39],
  [0.34, 2.34, -0.2],
]
const separate = [
  [0.51, 0.73, 0.82],
  [-0.74, 0.64, -0.77],
  [-0.16, -0.3, 1.42],
  [-0.53, -0.82, -0.52],
  [0.63, 0.1, 0.82],
  [0.24, 0.18, -1.56],
  [0.1, 0.7, -0.4],
]
const angles = [
  [-5, -11, -6],
  [21, 16, 9],
  [-28, -26, 6],
  [10, 16, -14],
  [22, -12, 19],
  [11, 38, -12],
  [-10, 12, -8],
]
const dissectVertex = `
 attribute vec2 assembly;
 uniform mat4 placements[${organs.length}];
 uniform float extent;
 uniform float chosen;
 varying float component;
`
const moveParts = `
  component=assembly.x;
  if (chosen>=0.) {
    mat4 m=placements[int(assembly.x)];
    p=(m*vec4(p,1.)).xyz;
    norm=mat3(m)*norm;
    float grain=assembly.y;
    float s=extent*(grain-.5);
    if (assembly.x>1.5 && assembly.x<2.5){
      p+=s*(vec3(p.xy*.65,p.z)*.81+vec3(.73*grain,.26,.55));
    } else if (assembly.x>.5 && assembly.x<3.5) {
      p+=s*vec3(.56,.45,1.03);
    }
  }
`
const scanLine = `
 vec3 radiograph(vec3 beam, float d, float y) {
   float cut=step(.02,abs(d-.925));
   float trace=.76+.24*step(1.,mod(y,3.));
   return mix(vec3(.9,.985,1.),beam*trace,cut);
 }
`
const dissectFragment = `
 ${scanLine}
 uniform float extent;
 uniform float chosen;
 uniform vec4 probe;
 varying float component;
`
const seeThrough = `
  if(chosen>=0.){
    float on=1.-step(.5,abs(chosen-component));
    float border=pow(1.-abs(dot(V,N)),2.);
    c=mix(c,c*vec3(.57,.68,.89)+vec3(.07,.083,.155)*border, (1.-on)*(.43+extent*.42));
    c+=on*vec3(.12,.036,.012)*border;
    // Positive radius for a live cut, 0 for the skin, -1 for exposed wires, -2 for the rim.
    if(probe.z!=0.){
      vec2 local=(gl_FragCoord.xy-probe.xy)/probe.w;
      float d=probe.z>0. ? length(local)/probe.z : (probe.z == -1. ? 0. : .99);
      if(d<1.){
        if((component<3.5 || component>5.5) && d<.87) discard;
        float halo=clamp(.58*L+.96*border,0.,1.);
        vec3 beam=mix(vec3(.0,.055,.73),vec3(.46,.84,1.),halo);
        c=probe.z<0.?beam:radiograph(beam,d,local.y);
        if(kind>2.5&&kind<3.5)c=vec3(1.,.28,.025);
      }
    }
  }
`
// Once the pose settles, the moving aperture only needs the surface, rim and exposed wiring.
function createScanner(renderer, scene, cam, probe) {
  const settleAt = 4
  let stillFrames = 0
  let composite
  const layers = []
  function dispose() {
    for (const layer of layers) layer.dispose()
    layers.length = 0
    composite?.geometry.dispose()
    composite?.material.dispose()
    composite = null
    stillFrames = 0
  }
  function prepare() {
    for (let i = 0; i < 3; i++) {
      const texture = new T.CanvasTexture(renderer.domElement)
      texture.generateMipmaps = false
      texture.minFilter = T.LinearFilter
      texture.flipY = false
      layers.push(texture)
    }
    const material = new T.ShaderMaterial({
      uniforms: { probe, skin: { value: layers[0] }, core: { value: layers[1] }, rim: { value: layers[2] } },
      vertexShader: `varying vec2 sampleUV;
        void main(){ sampleUV=uv; gl_Position=vec4(position.xy,0.,1.); }`,
      fragmentShader: `varying vec2 sampleUV;
        uniform sampler2D skin, core, rim;
        uniform vec4 probe;
        ${scanLine}
        void main(){
          vec2 local=(gl_FragCoord.xy-probe.xy)/probe.w;
          float d=length(local)/probe.z;
          vec4 c;
          if(d>=1.) c=texture2D(skin,sampleUV);
          else {
            c=d<.87 ? texture2D(core,sampleUV) : texture2D(rim,sampleUV);
            if(c.a>0. && c.r<=c.b) c.rgb=radiograph(c.rgb/c.a,d,local.y)*c.a;
          }
          gl_FragColor=c;
        }`,
      depthTest: false,
      depthWrite: false,
    })
    composite = new T.Mesh(new T.PlaneGeometry(2, 2), material)
    composite.frustumCulled = false
  }
  return {
    dispose,
    invalidate() {
      stillFrames = 0
    },
    get settled() {
      return stillFrames > 0
    },
    draw() {
      if (++stillFrames < settleAt || reduceMotion.matches) {
        renderer.render(scene, cam)
        return
      }
      if (stillFrames === settleAt) {
        if (!composite) prepare()
        const radius = probe.value.z
        layers.forEach((layer, i) => {
          probe.value.z = -i
          renderer.render(scene, cam)
          renderer.copyFramebufferToTexture(layer)
        })
        probe.value.z = radius
      }
      renderer.render(composite, cam)
    },
  }
}

function pose(state, cam, root, uniforms) {
  const { width: w, height: h } = state
  const span = state.value
  const bend = span / (organs.length - 1)
  const current = state.highlight < 0 ? state.index : state.highlight
  const energyIn = reduceMotion.matches ? 0 : energy
  const unravel = clamp(0.08 + 0.91 * bend + Math.sin(bend * Math.PI) * 0.13)
  const focus = Math.sin(bend * Math.PI * 2.5)
  const matrix = uniforms.placements.value
  uniforms.extent.value = unravel
  uniforms.chosen.value = current
  for (const [i, r] of angles.entries()) {
    const a = positions[i],
      offset = separate[i]
    const f = clamp(1 - Math.abs(span - i)) * 0.16 * Math.min(span, 1)
    const t = unravel + f
    const M = matrix[i].makeRotationFromEuler(
      new T.Euler(r[0] * rad * t, r[1] * rad * t, r[2] * rad * t, 'ZXY'),
    )
    const pivot = point(a).multiplyScalar(0.64)
    const shift = pivot.clone().sub(pivot.applyMatrix4(M)).addScaledVector(point(offset), t)
    M.setPosition(shift)
  }
  cam.aspect = w / h
  cam.updateProjectionMatrix()
  const size = Math.max(6.18 / cam.aspect, 5.27 + 0.7 * bend)
  cam.position.z = size / (2 * Math.tan((cam.fov * rad) / 2))
  cam.updateMatrixWorld()
  root.position.set(0.02, 0.04, 0)
  root.rotation.set(
    (-6 + 16 * focus - 8 * bend) * rad,
    (7 + 18 * Math.sin(bend * Math.PI * 1.56)) * rad,
    (-6 + 4 * focus + 7 * bend) * rad,
    'YXZ',
  )
  root.scale.setScalar((0.8 - 0.15 * unravel) * (1 + energyIn * 0.016))
  root.updateMatrixWorld()
  for (let i = 0; i < positions.length; i++) {
    const p = point(positions[i]).applyMatrix4(matrix[i])
    p.applyMatrix4(root.matrixWorld).project(cam)
    state.connect(i, w * (1 + p.x) * 0.5, h * (1 - p.y) * 0.5)
  }
}

function illustrate(state, scanner, cam, root, uniforms, now) {
  const { width: w, height: h, lens } = state
  if (!w || !h) return
  if (!scanner) {
    const targets = [
      [561, 116],
      [303, 87],
      [230, 215],
      [319, 423],
      [547, 339],
      [425, 359],
      [410, 48],
    ]
    const k = Math.min((w * 1.23) / 756, h / 507)
    $('sample').style.backgroundSize = k * 756 + 'px auto'
    targets.forEach(([a, b], i) => state.connect(i, w / 2 + (a - 378) * k, h / 2 + (b - 253.5) * k))
    return
  }
  const canvas = $('animal')
  const resolution = canvas.width / w
  if (!scanner.settled) pose(state, cam, root, uniforms)
  const matrix = uniforms.placements.value
  const center = wyrmSpine
    .getPointAt(state.scan(now))
    .applyMatrix4(matrix[organs.indexOf('core')])
    .applyMatrix4(root.matrixWorld)
    .project(cam)
  const edge = lens + 7
  const x = clamp(w * (1 + center.x) * 0.5, edge, w - edge)
  const y = clamp(h * (1 - center.y) * 0.5, edge, h - edge)
  const sx = x * resolution,
    sy = ((h - y) * canvas.height) / h
  const probe = uniforms.probe.value
  if (scanner.settled && sx === probe.x && sy === probe.y) return
  state.locate(x, y)
  probe.set(sx, sy, lens, resolution)
  scanner.draw()
}

const specimens = ['suture', 'burst', 'vitriol', 'pupils'].map((name) => files[name + '.jpg'])
function buildSpecimen(id) {
  const rand = chamberRandom(151 + id * 127)
  const { part, bar, chisel, bulb, cable, tile, radial, finish } = ironwork(rand)
  part(specimens[id].name)
  const chrome = 0,
    onyx = 1,
    silver = 2,
    ivory = 3,
    orange = 4,
    beam = 5,
    acid = 6,
    teal = 7,
    optic = 8,
    red = 9
  if (id === 0) {
    for (let i = 0; i < 7; i++) {
      const a = (tau * i) / 7
      const U = radial(a, 1),
        V = radial(a + Math.PI * 0.5, 1)
      const c = U.clone().multiplyScalar(0.58)
      c.z = rand(-0.13, 0.16)
      bulb(c, v3(0.232, 0.25, 0.3), silver, 28, i / 7)
      const p = U.clone().multiplyScalar(0.8)
      tile(p, V.clone().multiplyScalar(0.32), v3(0, 0, 0.32), U.clone().multiplyScalar(0.058), silver, i / 7)
      for (let k = 0; k < 3; k++) {
        const dy = (k - 1) * 0.08
        bar(c.clone().addScaledVector(V, dy), v3(0.08, 0.01, 0.44 + dy), 0.032, onyx, 10)
      }
    }
    for (let i = 0; i < 72; i++) {
      const p = radial(rand(0, tau), rand(0, 0.56), rand(0.14, 0.46))
      const a = rand(-1, 0.7)
      tile(
        p,
        radial(a, rand(0.04, 0.14)),
        radial(a + Math.PI * 0.5, rand(0.032, 0.09)),
        v3(0, 0, rand(0.025, 0.098)),
        i % 7 === 0 ? chrome : onyx,
      )
    }
    for (let i = 0; i < 22; i++) {
      const a = rand(0, tau),
        p = radial(a, rand(0.51, 0.93), rand(0.36, 0.6))
      const end = radial(a + rand(-1, 1), rand(0.31, 0.7), rand(0.36, 0.52))
      const arch = p
        .clone()
        .lerp(end, 0.42)
        .add(v3(rand(-0.32, 0.27), rand(-0.16, 0.33), rand(-0.14, 0.23)))
      const curve = bez([p, arch, end])
      cable((t) => curve.getPoint(t), rand(0.0014, 0.0047), i % 8 === 0 ? red : chrome, 13, 4)
    }
    for (const sign of [-1, 1]) {
      bar(v3(0.31 * sign, 0.005, 0.44), v3(1.39 * sign, 0, 0.44), 0.045, beam, 12, 0.018)
      for (let j = 0; j < 5; j++) {
        const a = rand(-0.085, 0.085)
        bar(v3(0.27 * sign, a, 0.45), v3(rand(0.67, 1.52) * sign, a * 0.29, 0.42), rand(0.003, 0.012), red, 6)
      }
    }
  } else if (id === 1) {
    for (let i = 0; i < 194; i++) {
      const a = rand(0, tau)
      const root = radial(a, rand(0.01, 0.29), rand(-0.26, 0.26))
      const t = rand(0.24, 1.21),
        tip = radial(a + rand(-0.53, 0.51), t, rand(-0.6, 0.76))
      tip.x *= 1.27
      tip.y *= 0.67
      const w = rand(0.008, 0.106)
      chisel(
        root,
        tip,
        w,
        w * rand(0.09, 0.84),
        rand(-2, 1.8),
        i % 28 === 0 ? orange : i % 5 === 0 ? silver : i % 3 ? chrome : onyx,
      )
    }
    for (let i = 0; i < 39; i++) {
      const d = rand(0.55, 1.5) * (i % 2 ? 1 : -1),
        n = rand(-0.4, 0.47),
        z = rand(-0.57, 0.65)
      cable(
        (t) => v3(d * t, n * t + n * Math.sin(t * 4) * 0.56, z * t + Math.sin(t * 6 + i) * t * 0.14),
        rand(0.002, 0.012),
        i % 13 === 0 ? red : chrome,
        25,
        6,
      )
    }
    for (let i = 0; i < 30; i++) {
      const p = radial(rand(0, tau), rand(0.56, 1.07), rand(-0.67, 0.73))
      tile(p, radial(i, 0.025), radial(i + 1.57, 0.015), v3(0, 0, 0.03), i % 3 ? silver : onyx)
    }
  } else if (id === 2) {
    for (let k = 0; k < 20; k++) {
      const angle = k * 2.42
      const phase = k * 0.47
      const radius = rand(0.49, 0.85)
      const thick = k < 5 ? 0.105 : rand(0.007, 0.054)
      const orbit = (t) => {
        const a = t * tau
        const r = radius + 0.265 * Math.sin(a * 3 + phase)
        return v3(
          Math.cos(2 * a + angle) * r,
          Math.sin(2 * a + angle) * r * 0.85,
          0.47 * Math.sin(3 * a + angle),
        ).applyAxisAngle(v3(1, 0, 0), 0.37 * k)
      }
      cable(
        orbit,
        thick,
        k % 5 === 0 ? ivory : k % 3 ? onyx : acid,
        138,
        k < 5 ? 12 : 7,
        (t) => t * 6 + phase,
        k < 5 ? 0.49 : 1,
      )
    }
    for (let i = 0; i < 14; i++) {
      const a = rand(0, tau),
        s = rand(-1, 1)
      const p = radial(a, rand(0.65, 0.94), rand(-0.54, 0.54))
      const q = radial(a + 2.7, rand(0.62, 1.33), rand(-0.42, 0.47))
      const tip = radial(a + 1.4, rand(0.99, 1.28), s * 0.74)
      const curve = bez([p, tip, q])
      cable(
        (t) => curve.getPoint(t),
        (t) => 0.097 * Math.pow(Math.sin(t * Math.PI), 0.59) + 0.002,
        i % 5 === 0 ? ivory : i % 2 ? acid : chrome,
        48,
        9,
        (t) => t * 6.28 + s,
        0.115,
      )
    }
  } else {
    for (let k = 0; k < 6; k++) {
      const a = (k * tau) / 6 + 0.31
      const tip = radial(a, rand(0.45, 0.67), rand(-0.31, 0.35))
      const bottom = v3(0.18, -0.97, -0.39)
      const bend = v3(tip.x * 0.43, -0.24, tip.z)
      const curve = bez([bottom, bend, tip])
      cable((t) => curve.getPoint(t), 0.014, k % 2 === 0 ? teal : chrome, 29)
      for (let j = 0; j < 14; j++) {
        const size = j === 0 ? 0.188 : rand(0.041, 0.128)
        const b = rand(0, tau)
        const center = tip
          .clone()
          .add(radial(b, j === 0 ? 0 : rand(0.063, 0.318), j === 0 ? 0.188 : rand(-0.21, 0.11)))
        const tint = j === 0 || j % 5 === 0 || k === 2 ? optic : j % 3 ? ivory : orange
        bulb(center, size, tint, tint === optic ? 22 : 13)
        if (tint === optic)
          bulb(center.clone().add(radial(b, 0.94 * size, 0.23 * size)), size * 0.17, chrome, 9)
        bar(tip, center, 0.0085, chrome, 6)
      }
    }
    for (let j = 0; j < 29; j++) {
      const angle = j * 2.4,
        tip = radial(angle, rand(0.98, 1.42), rand(-0.92, 0.4))
      const stem = bez([v3(rand(0.1, 0.28), -0.97, -0.38), radial(angle + 0.72, 0.52, -0.41), tip])
      const wide = j % 3 !== 1
      cable(
        (t) => stem.getPoint(t),
        (t) => (wide ? 0.042 : 0.006) * Math.sin(t * Math.PI) + 0.002,
        wide ? teal : j % 2 === 1 ? chrome : orange,
        32,
        6,
        (t) => j + t * 6.1,
        wide ? 0.13 : 1,
      )
    }
  }
  return finish()[0]
}

const phylumVertex = `
  attribute vec2 alloy;
  uniform float t,heat,kick,reflection;
  uniform int genus;
  varying vec3 norm,eye,local;
  varying vec2 kind;
  mat2 rotation(float a){float c=cos(a),s=sin(a);return mat2(c,s,-s,c);}
  void main() {
    vec3 p=position;
    vec3 n=normal;
    float f=alloy.y;
    float beat=sin(2.1*t+f*6.283);
    if(genus==0) {
      if (alloy.x<4.5 && p.z<.7) {
        float rise = alloy.x>1.5 ? .1+.34*heat : .033+heat*.1;
        p.xy *= 1.+rise*(.5+.5*beat)+.13*kick;
        p.z += rise*beat;
      } else if (alloy.x>=4.5) {
        p.y*=1.2+heat*2.9+kick*1.77;
        p.x*=.95+heat*.5+.086*sin(t*3.+p.x+f);
      }
    } else if(genus==1) {
      float k=pow(.5+.5*sin(t*1.6+f*2.1),3.);
      p*=(.77+(.28+.46*heat)*k)+kick*.29;
      float r = f*heat*.83+.082*sin(t+f*12.);
      p.yz=rotation(r)*p.yz;
      n.yz=rotation(r)*n.yz;
    } else if(genus==2) {
      float r = (f-.5)*(t*.67+heat*2.8);
      p.xz=rotation(r)*p.xz;
      n.xz=rotation(r)*n.xz;
      p*=.87+.18*sin(f*12.8+t+kick)+heat*.2;
    } else {
      float arc=sin(p.y*2.1+t*1.9+p.z);
      p.x+=arc*.076;
      p.y+=.041*cos(t*1.46+p.x*3.)+kick*.14;
      p.z+=heat*p.y*.55;
    }
    vec4 view=modelViewMatrix*vec4(p,1.);
    eye=view.xyz;
    norm=normalMatrix*n;
    local=p;
    kind=alloy;
    gl_Position=projectionMatrix*view;
  }`
const phylumFragment = `
  uniform float t,heat,kick,reflection;
  uniform vec2 gaze;
  uniform sampler2D skin;
  varying vec3 norm,eye,local;
  varying vec2 kind;
  float line(float x,float a,float b){return 1.-smoothstep(b,b+.021,abs(x-a));}
  void main() {
    vec3 n=normalize(norm),v=normalize(eye);
    vec3 r=reflect(v,n);
    float material = kind.x;
    float b=r.y+.32*r.z-.13*r.x;
    float f=pow(max(0.,1.-abs(dot(v,n))),2.4);
    float shade=.45+.55*max(0.,dot(n,normalize(vec3(-.35,.76,.64))));
    float sheen = .81*line(b,.62,.17) + .98*line(b,.37,.026)+.9*line(b,-.44,.047)+
      .29*line(b,-.23,.065)+.61*line(b,.02,.012)+.92*line(r.x+.21*r.z,.59,.054);
    float light = pow(max(0.,dot(r,normalize(vec3(-.48,.64,.75)))),19.);
    vec3 env=texture2D(skin,.5+.47*r.xy+.018*local.xy,1.2).rgb;
    vec3 reflected = vec3(.04,.05,.074)+vec3(.8,.86,.97)*sheen*(.38+.24*shade)+.94*light+env*.78;
    vec3 c=reflected+.28*f;
    if(material>.5 && material<1.5) c=env*.47+reflected*.24 + light*.5+f*.23;
    if(material>1.5 && material<2.5) c=vec3(.71,.75,.83)*shade*shade+.35*reflected+.31*f+.43*light;
    if(material>2.5 && material<3.5 || material>7.5 && material<8.5) {
      c=vec3(.97,.94,.89)*shade+.21*reflected+f*.18+.19*light;
    }
    if(material>3.5 && material<4.5)c=vec3(1.12,.23,.014)*shade+env*.17+light*.63+.23*f;
    if(material>4.5 && material<5.5)c=vec3(1.3,.09+.12*heat+.088*kick,.007)+.21*light;
    if(material>5.5 && material<6.5)c=vec3(.69,1.,0.)*(.49+.42*sheen+.44*shade)+.36*env+.27*light;
    if(material>6.5 && material<7.5)c=vec3(.0,.6,.78)*(.67*shade+.32*sheen)+env*.17+light*.53;
    if(material>7.5 && material<8.5) {
      float blink=smoothstep(.955,.998,sin(t*1.39+6.*kind.y));
      vec3 axis=normalize(vec3(gaze*.53,.89)+.12*vec3(sin(kind.y*30.),cos(kind.y*14.),0.));
      float d=length(n-axis)+blink*.88;
      vec3 diffraction=.53+.48*cos(vec3(.2,2.3,4.4)+d*35.+t*1.2+kind.y*3.);
      vec3 iris=vec3(.018,.021,.028)+diffraction*smoothstep(.21,.31,d)*(1.-smoothstep(.384,.49,d));
      iris+=vec3(.6,.39,.46)*(line(d,.45,.019)+.47*line(d,.274,.009));
      c=mix(c,iris+.18*env+.54*light,1.-smoothstep(.535,.56,d));
    }
    if(material>8.5)c=vec3(1.,.096,.014)*(.73+sheen*.29)+.46*light;
    if(reflection>.5)c*=vec3(.44,.53,.64);
    gl_FragColor=vec4(c,1.);
  }`

function specimenSet(scene, invalidate, mirrors = false) {
  const list = []
  const loader = new T.TextureLoader()
  let alive = true
  function build(id) {
    const file = specimens[id]
    const texture = loader.load(file.src, () => {
      if (alive) invalidate()
    })
    const uniforms = {
      t: { value: 0 },
      heat: { value: 0 },
      kick: { value: 0 },
      genus: { value: id },
      skin: { value: texture },
      gaze: { value: new T.Vector2() },
      reflection: { value: 0 },
    }
    const surface = new T.ShaderMaterial({
      uniforms,
      vertexShader: phylumVertex,
      fragmentShader: phylumFragment,
      side: T.DoubleSide,
    })
    const mesh = new T.Mesh(buildSpecimen(id), surface)
    mesh.name = file.name
    mesh.frustumCulled = false
    mesh.visible = false
    scene.add(mesh)
    let mirror
    if (mirrors) {
      const m = new T.ShaderMaterial({
        vertexShader: phylumVertex,
        fragmentShader: phylumFragment,
        side: T.DoubleSide,
        uniforms: { ...uniforms, reflection: { value: 1 } },
      })
      mirror = new T.Mesh(mesh.geometry, m)
      mirror.visible = false
      mirror.matrixAutoUpdate = false
      mirror.frustumCulled = false
      scene.add(mirror)
    }
    const item = { mesh, mirror, uniforms }
    list[id] = item
    return item
  }
  const water = new T.Matrix4().makeScale(1, -1, 1).setPosition(0, -2 * survey.water, 0)
  function place(id, pos, radius, time, heat, x, y, turn = 0, boost = 1) {
    const { mesh, mirror, uniforms } = list[id] || build(id)
    const t = reduceMotion.matches ? 0 : time
    mesh.visible = radius > 0
    mesh.position.copy(pos)
    mesh.scale.setScalar(radius)
    mesh.rotation.set(
      0.19 * Math.sin(t * 0.68 + id * 3) + y * 0.24,
      Math.sin(t * 0.71 + id) * 0.36 + x * 0.6 + turn,
      [0.55, -0.31, 0.2, 0.06][id] + 0.31 * Math.cos(t * 0.72 + id) + (id === 2 ? t * 0.28 : 0),
      'YXZ',
    )
    uniforms.t.value = t
    uniforms.kick.value = reduceMotion.matches ? 0 : energy * boost
    uniforms.heat.value = heat
    uniforms.gaze.value.set(x, y)
    if (mirror) {
      mesh.updateMatrix()
      mirror.matrix.multiplyMatrices(water, mesh.matrix)
      mirror.matrixWorldNeedsUpdate = true
      mirror.visible = mesh.visible
    }
    return mesh
  }
  function clear() {
    list.forEach(({ mesh, mirror }) => {
      mesh.visible = false
      if (mirror) mirror.visible = false
    })
  }
  return {
    place,
    clear,
    dispose() {
      alive = false
      list.forEach(({ mesh, mirror, uniforms }) => {
        scene.remove(mesh)
        mesh.geometry.dispose()
        mesh.material.dispose()
        uniforms.skin.value.dispose()
        if (mirror) {
          scene.remove(mirror)
          mirror.material.dispose()
        }
      })
    },
  }
}

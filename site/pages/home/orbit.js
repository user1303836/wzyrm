const outsideVertex = `
  attribute vec2 alloy;
  uniform float when,voltage,life,closeness;
  uniform int district,assembly;
  varying vec2 finish;
  varying vec3 point,normalWorld,local;
  mat2 turn(float a) {float s=sin(a),c=cos(a);return mat2(c,s,-s,c);}
  void main(){
    vec3 p=position;
    vec3 n=normal;
    finish=alloy;
    local=p;
    float phase=alloy.y*6.283185;
    float tide=sin(when*.87+phase);
    float beat=voltage*.066;
    float angle=0.;
    if(district==0 && assembly<2){
      float ramp=smoothstep(7.7,22.,length(p.xy));
      float s=atan(p.y,p.x);
      float wave=sin(when*.76+3.*s);
      p.z+=ramp*(life*2.2*wave+voltage*(.23+tide)*4.);
      angle=ramp*(.035*wave*life+beat*tide);
      if(assembly==1)angle+=when*.037;
    } else if(district==1){
      if(assembly==1){
        angle=when*.095;
        p.z+=smoothstep(10.,22.,length(p.xy))*(1.81*tide*life+voltage*6.);
      } else if(assembly==2) {
        angle=when*-.071;
        p.xy*=1.+(1.-smoothstep(6.,13.,length(p.xy)))*(.052*tide*life+beat);
      }
    } else if(district==2){
      if(assembly==0){
        angle=-when*.13;
        p*=1.+life*.029*sin(p.x*.54+when*1.3)+beat;
        n=normalize(n+life*vec3(.036,.013,.01)*sin(p.zxy*.82+when));
      } else if(assembly==1){
        p.y+=life*1.56*sin(when*.7+.19*p.x+.035*p.y)+voltage;
        p.x+=life*.5*sin(when*.55+p.z*.35);
      }
    } else if(district==3 && assembly<2){
      angle=when*.106;
      float inclination=.36*sin(when*.66);
      p.yz=turn(inclination)*p.yz;
      n.yz=turn(inclination)*n.yz;
      if(assembly==1){
        p.xy*=1.+life*.039*tide+beat;
        p.z+=life*.32*tide+voltage*1.45;
      }
    } else if(district==4){
      if(assembly==1) p.y*=1.+.087*tide*life+beat;
      if(assembly==2) angle=when*.32;
    }
    p.xy=turn(angle)*p.xy;
    n.xy=turn(angle)*n.xy;
    normalWorld=mat3(modelMatrix)*n;
    vec4 v=modelMatrix*vec4(p,1.);
    point=v.xyz;
    gl_Position=projectionMatrix*viewMatrix*v;
  }`

const outsideFragment = `
  ${layeredMetal}
  varying vec2 finish;
  varying vec3 point,normalWorld,local;
  uniform sampler2D environment;
  uniform vec2 gaze;
  uniform int district,assembly;
  uniform float when,voltage,life,closeness,wire,opening;
  float cut(float v,float a,float r,float soft){
    return 1.-smoothstep(r,r+soft,abs(v-a));
  }
  vec3 chrome(vec3 r, vec3 pos,float intensity) {
    vec3 s=normalize(r+.0016*pos);
    float light=s.y+.23*s.z-.12*s.x;
    float shade=.68*s.x-.75*s.z;
    vec2 uv=vec2(.5)+.456*s.xy;
    vec3 mirror=texture2D(environment,uv,1.4).rgb;
    vec3 film=texture2D(environment,vec2(.51)+s.zx*.43,3.3).rgb;
    vec3 silver=vec3(.009,.011,.016);
    silver+=vec3(.7,.78,.93)*(.16+.61*max(0.,s.y))*max(.0,s.y);
    float head=cut(light,.53,.089,.099)+cut(light,-.225,.029,.019)*.73;
    float sharp=cut(shade,-.32,.014,.011)+.53*cut(shade,-.41,.011,.004);
    float strip=cut(light,.689,.013,.019)+cut(s.x-s.y*.47,.719,.078,.064);
    float floorLight=cut(light,-.71,.069,.12)+.87*cut(light,-.86,.021,.006);
    silver+=vec3(.91,.94,1.)*(head+.99*strip+floorLight*.46+sharp);
    silver*=.45+mirror*.68+intensity*.33;
    silver+=mirror*mirror*(.31+.66*intensity)+film*.12;
    silver+=vec3(.055,.24,.71)*cut(light,-.43,.014,.057)*cut(s.z,.15,.46,.14);
    silver+=vec3(.81,.132,.02)*cut(s.x+.23*s.y,.29,.016,.018)*cut(s.z,-.4,.47,.09);
    return silver;
  }
  void main(){
    if(section.w>0.&&covered(point))discard;
    vec3 delta=point-cameraPosition;
    vec3 v=normalize(delta);
    float distance=length(delta);
    vec3 n=normalize(normalWorld);
    vec3 r=reflect(v,n);
    float edge=pow(1.-min(1.,abs(dot(n,v))),3.);
    float seed=finish.y;
    float material=finish.x;
    float dark=1.-.91*smoothstep(32.,194.,distance);
    if(wire>.5){
      vec3 fine=mix(vec3(.08,.25,.93),vec3(.74,.85,1.),step(.67,seed));
      if(material>3.5&&material<5.5)fine=vec3(1.,.13,.025);
      gl_FragColor=vec4(fine*dark*(.22+.72*seed)*(1.+voltage),1.);
      return;
    }
    float intensity=.29+.78*seed;
    float shine=pow(max(0.,dot(normalize(vec3(-.46,.65,.86)),r)),41.);
    float light=max(0.,dot(n,normalize(vec3(-.51,.77,.3))));
    vec3 steel=chrome(r,point,intensity);
    vec3 color=steel*(.75+.34*seed);
    vec3 rim=vec3(.75,.86,1.)*edge;
    if(material>.5 && material<1.5) color=steel*steel*.28+vec3(.002,.004,.009);
    if(material>1.5 && material<2.5)color=.33*steel+vec3(.71,.74,.79)*(.14+.93*light);
    if(material>2.5 && material<3.5)color=vec3(.007,.119,.82)*(.36+.73*light+steel.r)+vec3(.04,.32,1.)*steel.g+.17*steel*steel;
    if(material>3.5 && material<4.5)color=vec3(.95,.072,.004)*(.43+.51*light+.46*steel.g)+.17*steel;
    if(material>4.5 && material<5.5)color=vec3(1.49,.14+.106*voltage,.007)+.048*steel;
    if(material>5.5 && material<6.5)color=vec3(.58,1.,.004)*(.58+.83*light+.78*steel.r)+.19*steel;
    if(material>6.5 && material<7.5)color=vec3(.13,.15,.21)*light+.23*steel;
    if(material>8.5){
      vec2 q=local.xy-gaze*.81;
      float d=length(q);
      float a=atan(q.y,q.x);
      float slit=sin(a*164.+d*.8+when*.44);
      float comb=sin(a*67.-.35*d+when*.21);
      float grain=.61+.44*slit+.34*comb;
      vec3 ink=vec3(.003,.004,.009);
      float pupil=2.16+.23*sin(when*1.72)+voltage*.58;
      float open=smoothstep(pupil,pupil+.09,d);
      ink+=open*(vec3(.012,.13,.94)*(.44+grain)+vec3(.57,.83,1.)*cut(d,pupil+.21,.12,.23));
      ink+=vec3(.19,.6,1.)*(cut(d,4.49,.02,.09)+cut(d,4.77,.04,.06))*grain;
      ink+=vec3(.92,.075,.012)*cut(d,pupil-.1,.047,.03);
      color=mix(ink+.12*steel,steel,smoothstep(4.9,5.66,d));
    }
    if(district==0 && assembly<2)color*=.23+.77*smoothstep(7.,19.,length(local.xy));
    if(district==2 && assembly==0)color*=1.27;
    if(district==5 && assembly==1)color*=.68;
    if(district==4 && assembly==1){
      color+=vec3(.85,.077,.012)*exp(-abs(local.y)*.19)*(.16+.8*seed);
    }
    color+=rim*.31+shine*.83;
    float a=max(magnification,.57*(1.-smoothstep(.5,13.,distance)));
    if(a>.005&&material<8.5){
      float kind=material<.5?(seed<.39?14.:15.):material>7.5?5.:material>6.5?1.:material>5.5?17.:material>4.5?9.:material;
      color=mix(color,finishLayer(environment,local,n,-v,kind,seed,.5,when,voltage),a);
    }
    color*=dark*(.9+.16*closeness);
    gl_FragColor=vec4(color*opening,1.);
  }`

function orbitalView(scene, frame, invalidate, maps) {
  const layers = new Map()
  const shared = {
    ...maps,
    environment: { value: frame },
    voltage: { value: 0 },
    life: { value: 0 },
    gaze: { value: new T.Vector2() },
    wire: { value: 0 },
    when: { value: 0 },
    opening: { value: 0 },
  }
  function mount(i) {
    if (layers.has(i)) return
    const group = new T.Group()
    if (i !== 0 && i !== 5) {
      const { target, from } = orbits[i]
      group.position.copy(point(target))
      group.lookAt(point(from))
    }
    for (const [assembly, geometry] of forgeOrbit(i).entries()) {
      const material = new T.ShaderMaterial({
        uniforms: {
          ...shared,
          district: { value: i },
          assembly: { value: assembly },
          closeness: { value: 0 },
        },
        vertexShader: outsideVertex,
        fragmentShader: outsideFragment,
        side: T.DoubleSide,
      })
      const mesh = new T.Mesh(geometry, material)
      mesh.name = geometry.name
      mesh.renderOrder = 20 + assembly
      group.add(mesh)
    }
    layers.set(i, group)
    scene.add(group)
  }
  let timer = 0
  const idle = window.requestIdleCallback?.bind(window) || ((fn) => setTimeout(fn, 30))
  const order = [0, 5, 1, 3, 2, 4]
  function prepare() {
    const i = order.find((id) => !layers.has(id))
    if (i == null) return
    mount(i)
    layers.get(i).visible = false
    if (shared.opening.value > 0) invalidate()
    timer = idle(prepare)
  }
  timer = idle(prepare)
  const eyeRotation = new T.Quaternion(),
    angles = new T.Euler()
  let wheel
  function printScene(state, renderer, wide) {
    if (!wheel) {
      mount(1)
      wheel = memoryWheel(layers.get(1), shared, invalidate)
    }
    wheel.draw(state, renderer, wide)
  }
  function approach(camera, state, wide) {
    const { opening, ax, ay, az, pan, tilt, orbitRadius, bank, x, y } = state
    const dive = clamp(state.pupil / 0.48)
    shared.opening.value = clamp(opening * 5) * clamp((1 - dive) * 6)
    shared.wire.value = Number(state.wire)
    shared.life.value = reduceMotion.matches ? 0 : 1
    shared.voltage.value = reduceMotion.matches ? 0 : energy
    shared.gaze.value.set(x * (1 - dive), y * (1 - dive))
    const seconds = reduceMotion.matches ? 0 : state.time
    shared.when.value = seconds
    if (dive === 1) return
    if (!opening) {
      layers.forEach((group) => (group.visible = false))
      return
    }
    const t = opening
    const ease = t * t * (3 - 2 * t)
    const yaw = pan + (1 - dive) * (x * 0.13 + 0.041 * Math.sin(seconds * 0.44))
    const pitch = clamp(tilt + (1 - dive) * (y * 0.118 + 0.02 * Math.sin(0.69 * seconds)), -1.56, 1.56)
    const radius =
      6.26 + (orbitRadius * clamp(1.16 / wide, 1, 1.61) - 6.26) * (1 - dive * dive * (3 - 2 * dive))
    const away = v3(Math.cos(pitch) * Math.sin(yaw), Math.sin(pitch), Math.cos(pitch) * Math.cos(yaw))
    const eye = away.multiplyScalar(radius).add(v3(ax, ay, az))
    const arch = (12 - 0.85 * camera.position.z) * Math.sin(Math.PI * t)
    camera.position.lerp(eye, ease)
    camera.position.z += arch
    angles.set(-pitch, yaw, bank + 0.033 * x + 0.027 * Math.cos(0.47 * seconds), 'YXZ')
    eyeRotation.setFromEuler(angles)
    camera.quaternion.slerp(eyeRotation, ease)
    mount(0)
    mount(state.destination)
    for (const [id, group] of layers) {
      const gap = group.position.distanceTo(camera.position)
      group.visible = true
      for (const [i, mesh] of group.children.entries()) {
        mesh.visible = id === 5 || i === 0 || gap < (id === 0 ? 129 : 102)
        mesh.material.wireframe = state.wire
        mesh.material.uniforms.closeness.value = 1 - clamp((gap - 27) / 60)
      }
    }
  }
  function pick(camera, x, y) {
    const origin = camera.position
    const dir = v3(x, y, 0.45).unproject(camera).sub(origin).normalize()
    let hit = -1,
      near = Infinity
    for (const [i, o] of orbits.entries()) {
      const v = point(o.target).sub(origin)
      const d = dir.dot(v)
      if (d <= 0 || d > near) continue
      if (v.lengthSq() - d * d < o.radius * o.radius) {
        near = d
        hit = i
      }
    }
    return hit
  }
  return {
    approach,
    pick,
    printScene,
    hit: (x, y) => wheel?.hit(x, y) ?? -1,
    release: () => wheel?.clear(),
    dispose() {
      wheel?.dispose()
      if (window.cancelIdleCallback) window.cancelIdleCallback(timer)
      else clearTimeout(timer)
      layers.forEach((group) => {
        for (const mesh of group.children) {
          mesh.geometry.dispose()
          mesh.material.dispose()
        }
        scene.remove(group)
      })
      layers.clear()
    },
  }
}

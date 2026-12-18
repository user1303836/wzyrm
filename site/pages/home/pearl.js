function makePearl(root) {
  const group = new T.Group()
  root.add(group)
  const gem = new T.ShaderMaterial({
    uniforms: { heat: { value: 0 }, kick: { value: 0 }, tension: { value: 0 } },
    vertexShader: `
   varying vec3 n;
   varying vec3 ray;
   void main(){
    n=normalMatrix*normal;
    vec4 pos=modelViewMatrix*vec4(position,1.);
    ray=pos.xyz;
    gl_Position=projectionMatrix*pos;
   }`,
    fragmentShader: `
   varying vec3 n;
   varying vec3 ray;
   uniform float heat;
   uniform float kick;
   uniform float tension;
   void main(){
    vec3 N=normalize(n);
    vec3 D=normalize(ray);
    vec3 R=reflect(D,N);
    float edge=1.-clamp(dot(N,-D),0.,1.);
    vec3 light=normalize(vec3(-.48,.58,.87));
    float highlight=pow(max(0.,dot(light,R)),36.);
    float stripe=1.-smoothstep(.02,.064,abs(.68*R.x+R.y-.75));
    float rim=pow(edge,.59);
    float spot=pow(max(0.,dot(-D,N)),8.);
    vec3 glass=mix(vec3(.0,.012,.31),vec3(.015,.26,1.),.69+N.y*.34);
    glass+=vec3(.12,.54,.88)*rim+.6*vec3(.0,.32,1.)*spot;
    glass+=vec3(.08,.28,.56)*(heat+.38*kick);
    glass=mix(glass,vec3(.99,.15,.005)+vec3(.3,.38,.08)*spot,tension);
    vec3 c=glass+stripe*.51+highlight*.96+vec3(.18,.32,.61)*pow(edge,2.);
    gl_FragColor=vec4(c,1.);
   }`,
  })
  const alloy = new T.ShaderMaterial({
    vertexShader: gem.vertexShader,
    fragmentShader: `
    varying vec3 n;
    varying vec3 ray;
    void main(){
     vec3 N=normalize(n),V=normalize(ray);
     vec3 r=reflect(V,N);
     float band=r.y-.37*r.z+.24*r.x;
     float v=.035+.18*abs(r.y)+.78*smoothstep(.19,.24,band)*(1.-smoothstep(.59,.71,band))+
       .9*(1.-smoothstep(.018,.097,abs(band+.59)))+.17*pow(1.-abs(dot(V,N)),2.);
     gl_FragColor=vec4(v*vec3(.89,.937,1.),1.);
    }`,
  })
  const orb = new T.Mesh(new T.SphereGeometry(0.157, 36, 24), gem)
  group.add(orb)
  const ring = new T.Mesh(new T.TorusGeometry(0.169, 0.021, 10, 64), alloy)
  ring.rotation.x = 0.38
  ring.rotation.y = -0.17
  group.add(ring)
  const stabiliser = ring.clone()
  stabiliser.scale.setScalar(1.04)
  stabiliser.rotation.x = 1.97
  stabiliser.rotation.z = 0.3
  group.add(stabiliser)
  const leaf = new T.SphereGeometry(1, 12, 8)
  const arms = []
  for (let i = 0; i < 18; i++) {
    const pivot = new T.Group()
    const petal = new T.Mesh(leaf, alloy)
    const long = i % 3 === 0 ? 1.33 : 1
    petal.scale.set(0.092 * long, 0.022, 0.024)
    petal.position.x = 0.073 * long
    pivot.rotation.z = (i * tau) / 18
    const hinge = new T.Group()
    hinge.position.set(0.155, 0, -0.025)
    hinge.add(petal)
    pivot.add(hinge)
    group.add(pivot)
    arms.push(hinge)
  }
  const screen = v3()
  const lever = $('molt')
  function render(k, heat, kick, open, w, h, camera) {
    const t = k * k * (3 - 2 * k)
    group.position.set(-0.99 * (1 - t), -0.77 * (1 - t), 0.39 + 0.25 * t + 0.13 * heat * (1 - t))
    const tiny = w < 520 && open === 1
    group.scale.setScalar((1 + heat * 0.23 + kick * 0.08 + Number(tiny) * 0.3) * (1 - 0.45 * t))
    gem.uniforms.heat.value = heat
    gem.uniforms.kick.value = kick
    gem.uniforms.tension.value = t
    stabiliser.rotation.y = 0.29 + heat * 1.7 + t * 0.9
    ring.rotation.x = 0.38 + 0.63 * heat
    for (const [i, hinge] of arms.entries()) {
      hinge.rotation.set(0.18 + i * 0.09, -1.43 + heat * 1.23 + kick * 0.32 - t * 0.19, 0.31 * heat, 'YZX')
    }
    if (open === 1) {
      group.getWorldPosition(screen).project(camera)
      const x = ((1 + screen.x) * w) / 2,
        y = ((1 - screen.y) * h) / 2
      lever.style.transform = 'translate3d(' + (x - 28) + 'px,' + (y - 28) + 'px,0)'
    }
  }
  return {
    render,
    show(visible) {
      group.visible = visible
    },
    dispose() {
      orb.geometry.dispose()
      leaf.dispose()
      ring.geometry.dispose()
      gem.dispose()
      alloy.dispose()
    },
  }
}

// Each channel is filtered by the GPU at its own footprint. A single sampler travels with every mesh.
function finishMaps() {
  const c = document.createElement('canvas')
  const width = (c.width = c.height = 256)
  const ctx = c.getContext('2d')
  const map = ctx.createImageData(width, width)
  const rand = chamberRandom(4417)
  const layers = [5, 13, 39, 93].map((n) => {
    const lattice = Float32Array.from({ length: n * n }, () => rand(-1, 1))
    return (u, v) => {
      const x = u * n,
        y = v * n,
        i = Math.floor(x),
        j = Math.floor(y)
      const a = x - i,
        b = y - j
      const row = (k) => lattice[(k % n) * n + i] * (1 - a) + lattice[(k % n) * n + ((i + 1) % n)] * a
      return row(j) * (1 - b) + row(j + 1) * b
    }
  })
  for (let y = 0; y < width; y++) {
    let cut = rand(-0.7, 0.7)
    const scratch = rand() > 0.968
    for (let x = 0; x < width; x++) {
      const i = 4 * (y * width + x),
        u = x / width,
        v = y / width
      const stain = layers[0](u, v) + 0.52 * layers[1](u, v) + 0.34 * layers[2](u, v) + 0.17 * layers[3](u, v)
      const a = u - 0.46,
        b = (v - 0.57) * 0.73
      const r = Math.hypot(a + 0.28 * b - 0.53 * b * b, b + 0.011 * stain)
      const ridge = Math.sin(293 * r + 3.8 * Math.atan2(b, a) + 7.8 * b)
      const residue = clamp((0.292 - r) * 13) * clamp(0.55 + 0.58 * ridge + 0.25 * stain)
      cut = 0.92 * cut + 0.08 * rand(-1, 1)
      map.data[i] = 128 + rand(-122, 122)
      map.data[i + 1] = 128 + 122 * cut + rand(-24, 24) - (scratch ? 114 * archMask(u) : 0)
      map.data[i + 2] = 128 + stain * 72
      map.data[i + 3] = 81 + 174 * residue
    }
  }
  function archMask(u) {
    return Math.sin(Math.PI * u)
  }
  ctx.putImageData(map, 0, 0)
  const texture = new T.CanvasTexture(c)
  return {
    patina: { value: texture },
    magnification: { value: 0 },
    fineFinish: { value: 1 },
    section: { value: new T.Vector4(0, 0, 0, 0) },
    exposureTime: { value: 0 },
  }
}

const layeredMetal = `
uniform sampler2D patina;
uniform float magnification, fineFinish, exposureTime;
uniform vec4 section;
bool covered(vec3 p){
  vec3 gaze=cameraPosition-section.xyz;
  float d=length(gaze);
  vec3 axis=gaze/max(d,.00000001);
  vec3 delta=p-section.xyz;
  float before=dot(delta,axis);
  vec3 lateral=delta-before*axis;
  float radius=section.w*clamp(1.-before/max(d,.00000001),.001,1.);
  return before>.0&&dot(lateral,lateral)<radius*radius;
}
vec2 foldMap(vec2 p){ return 1.-abs(mod(p,2.)-1.); }
float fifth(float x){ float t=x*x; return t*t*x; }
float softbox(float d,float w,float gloss) {
  float sigma=w+gloss;
  return w/(sigma*(1.+(d*d)/(sigma*sigma)));
}
vec3 oxide(float thickness, float nv) {
  // Optical path in a dielectric film at three visible wavelengths, in nanometres.
  float s=sqrt(.531+nv*nv*.469);
  return .53 + .47*cos((18.347*thickness*s)/vec3(650.,510.,445.) + vec3(.42,.66,.95));
}
vec3 finishLayer(sampler2D env, vec3 at, vec3 n, vec3 v, float metal, float seed, float seam,
                 float clock, float flux) {
  int k=int(metal+.5);
  bool polymer=k==16, glass=k==5, enamel=k==2||k==3||k==4||k==7;
  bool brush=k==14||k==15, dark=k==1, leaf=k==8;
  bool coated=k==10||k==17||glass||leaf;
  clock+=exposureTime;
  float facing=dot(n,v);
  if(facing<0.)n=-n;
  if(fineFinish<.1){
    vec3 r=reflect(-v,n);
    float gloss=brush?.057:polymer?.089:.023;
    float t=r.y-.26*r.z+.15*r.x+.08*sin(clock*.34);
    float light=softbox(t-.52,.062,gloss)+.61*softbox(t+.25,.026,gloss);
    light+=.55*softbox(t+.8,.098,gloss)+softbox(r.x+.43*r.z-.4,.021,gloss);
    vec3 c=textureLod(env,r.xy*.478+.5,brush?3.4:1.77).rgb*.73+light*vec3(1.,.96,.93);
    if(dark)c*=.21+light*.69;
    if(leaf)c=c*vec3(.43,.72,.57)+vec3(.0,.057,.02);
    if(k==3)c+=vec3(0.,.11,.69);
    if(k==2||polymer)c+=.47+.16*n.y;
    if(k==10||glass)c*=oxide(350.+226.*seed,abs(facing))*1.47+.36;
    if(k==9)c=vec3(1.1,.019,.002);
    if(k==17)c+=vec3(.43,1.,.017);
    if(k==6)c*=vec3(1.13,.71,.39);
    return c+.15*fifth(1.-abs(facing));
  }
  vec3 line=abs(n.y)>.96 ? vec3(0.,0.,1.) : vec3(0.,1.,0.);
  vec3 x=normalize(cross(line,n));
  #ifdef MACHINED
    vec2 xy=toolUV;
    // Construct the machining frame on the visible face, even on a rotated instance.
    vec2 ds=dFdx(xy), dt=dFdy(xy);
    float jacobian=ds.x*dt.y-ds.y*dt.x;
    vec3 direction=dFdx(at)*dt.y-dFdy(at)*ds.y;
    direction-=n*dot(n,direction);
    if(abs(jacobian)>1.e-15 && dot(direction,direction)>1.e-31)
      x=normalize(direction)*sign(jacobian);
    vec2 edgeGradient=vec2(dFdx(seam)*dt.y-dFdy(seam)*ds.y,dFdy(seam)*ds.x-dFdx(seam)*dt.x);
  #else
    vec3 axis=abs(n);
    vec2 xy=axis.y>max(axis.x,axis.z)?at.xz:axis.x>axis.z?at.zy:at.xy;
  #endif
  vec3 y=cross(n,x);
  vec2 uv=xy+vec2(seed,1.27*seed);
  float footprint=length(fwidth(xy));
  float close=(1.-smoothstep(.005,.031,footprint))*fineFinish;
  float wear=1.-smoothstep(.005,.052,seam);
  float ring=1.-smoothstep(.022,.092,abs(seam-.052));
  float grain=0., oil=.21*ring, stain=seed-.5;
  vec2 slope=vec2(0.);
  if(close>.006){
    vec4 smear=texture2D(patina,foldMap(uv*vec2(4.8,5.2)));
    vec4 raw=texture2D(patina,foldMap(uv*vec2(2.89,32.5)));
    float tide=texture2D(patina,foldMap(uv*.682)).b;
    stain=mix(stain*.38,smear.b-.5,close);
    float printMask=smoothstep(.51,.68,tide)*float(!leaf&&!polymer);
    float meniscus=ring*(.48+.75*stain)*(1.-.84*wear);
    float trace=max(0.,smear.a-.32)*printMask;
    oil=mix(oil,clamp(meniscus+trace*.57+max(0.,tide-.57)*.87,0.,1.),close);
    float machine=raw.g-.5;
    grain=close*machine;
    float scrape=brush ? 3.3 : 1.;
    slope=vec2((raw.r-.5)*.013,machine*.033*scrape)+(smear.rb-.5)*.027;
    slope*=close*(.51+.36*seed)*(glass?.27:1.);
    float grooves=1.-smoothstep(.00018,.0012,footprint);
    if(grooves>.01){
      vec2 marks=texture2D(patina,foldMap(uv*vec2(13.,106.))).rg-.5;
      float tool=sin(uv.y*3536.+stain*1.3);
      slope+=grooves*vec2(marks.x*.014,(marks.y*.028+.0025*tool)*scrape);
    }
    #ifdef MACHINED
      if(dot(edgeGradient,edgeGradient)>1.e-22){
        slope-=normalize(edgeGradient)*sign(jacobian)*wear*wear*.135*close;
      }
    #endif
  }
  float rough=dark?.092:glass?.049:polymer?.361:k==14?.297:k==15?.195:enamel?.217:leaf?.132:.113;
  rough=clamp(rough+.053*(seed-.5)+stain*.073+.19*grain-.041*wear+.088*oil,.035,.49);
  vec3 polished=normalize(n+.32*(x*slope.x+y*slope.y));
  n=normalize(n+x*slope.x+y*slope.y);
  float nv=max(.002,dot(n,v));
  vec3 r=reflect(-v,n);
  float a=rough*rough, aniso=brush?.79:leaf?.52:.09;
  float ax=max(.003,a*(1.-aniso*.8)),ay=a*(1.+1.83*aniso);
  float fres=fifth(max(0.,1.-nv));
  vec3 F0=vec3(.72,.744,.79);
  if(dark)F0=vec3(.143,.148,.176);
  else if(enamel||glass)F0=vec3(.041);
  else if(polymer)F0=vec3(.022);
  else if(k==14)F0=vec3(.49,.46,.43);
  else if(k==15)F0=vec3(.88,.909,.92);
  else if(k==6)F0=vec3(.96,.56,.18);
  else if(leaf)F0=vec3(.165,.309,.198);
  vec3 interference=oxide(212.+437.*seed+355.*stain+203.*oil,nv);
  if(coated||oil>.095){
    float weight=(k==10?.96:k==17?.87:glass?.42:leaf?.18:0.)+.43*oil;
    F0=mix(F0,F0*(.18+1.27*interference),clamp(weight,0.,1.));
  }
  F0=mix(F0,vec3(.88,.86,.83),.39*wear*(.74+stain));
  F0=clamp(F0,vec3(.0),vec3(.995));
  vec3 F=F0+(1.-F0)*fres;
  vec3 l=normalize(vec3(-.57+.23*sin(clock*.47),.72,.45+.2*cos(.41*clock)));
  vec3 h=normalize(l+v);
  float nl=max(dot(n,l),.0);
  vec3 u=vec3(dot(x,h)/ax,dot(y,h)/ay,max(0.,dot(n,h)));
  float denom=max(.001,dot(u,u));
  float D=1./(3.14159*ax*ay*denom*denom);
  float Gv=length(vec3(dot(x,v)*ax,dot(y,v)*ay,nv));
  float Gl=length(vec3(dot(x,l)*ax,dot(y,l)*ay,nl));
  float spec=dot(n,h)>0.?.5*nl*D/max(.001,nl*Gv+nv*Gl):0.;
  vec3 Fd=F0+(1.-F0)*fifth(max(0.,1.-dot(v,h)));
  float yaw=.09*sin(clock*.21);
  vec3 q=normalize(r+vec3(yaw,.041*sin(clock*.32),0.));
  float spread=ax+abs(dot(q,y))*ay;
  float cut=q.y-.27*q.z+.18*q.x;
  float strip=softbox(cut-.52,.038,spread)+.69*softbox(cut+.247,.016,spread);
  strip+=.8*softbox(cut+.82,.103,ay)+softbox(q.x+.48*q.z-.462,.013,ax);
  strip+=.32*softbox(cut-.643,.013,spread);
  vec3 bank=vec3(.95,.968,1.)*strip*strip*3.3;
  bank+=vec3(.12,.14,.17)*max(0.,q.y)+vec3(.17,.31,1.)*softbox(cut+.45,.008,spread);
  float lod=.83+rough*7.2+1.06*smoothstep(.008,.045,footprint);
  vec2 sampleAt=vec2(.5)+.454*q.xy+.045*q.zy;
  vec3 reflected=textureLod(env,sampleAt,lod).rgb;
  vec3 light=1.32*bank+reflected*reflected*(1.32+flux*.36);
  light+=vec3(1.42,1.196,.801)*softbox(cut+.146,.009,spread);
  light+=vec3(.412,.662,1.1)*softbox(q.x-.23*q.y-.41,.071,spread);
  vec3 c=(1.-rough*.52)*light*F+min(14.,spec)*Fd*.54;
  if(dark)c*=.163+1.14*fres+2.66*strip*strip;
  if(enamel||polymer){
    vec3 dye=k==2?vec3(.72,.76,.81):k==3?vec3(.002,.047,.72):k==4?vec3(.97,.003,.002):
             k==7?vec3(.041,.139,.035):vec3(.51,.64,.65);
    c+=(1.-F)*dye*(.089+.88*nl+.1*(1.+n.y));
    if(polymer)c+=.063*bank*(1.-rough);
  }
  if(polymer||glass){
    vec3 inside=refract(-v,n,polymer?.739:.666);
    vec2 uv2=inside.xy*.46+.5;
    vec3 transmitted=textureLod(env,uv2,polymer?5.3:lod+.4).rgb;
    if(glass) {
      transmitted.r=textureLod(env,uv2+.012*r.xy,lod+.51).r;
      transmitted.b=textureLod(env,uv2-.012*r.xy,lod+.51).b;
    }
    vec3 absorbed=exp(-(polymer?vec3(.74,.59,.48):vec3(.19,.085,.06))*(.73+seed)/(.3+nv));
    c+=transmitted*transmitted*(1.-F)*absorbed*(glass?1.46:.72);
    c+=polymer?vec3(.41,.57,.61)*max(0.,-dot(n,l)):interference*oil*.12;
  }
  // An optically smooth layer above the pigmented ceramic, or oil pooling in a recess.
  if(enamel||oil>.17){
    float mask=enamel ? .84 : smoothstep(.17,.61,oil);
    float fill=clamp(mask*(.84+.23*stain+.15*ring),0.,1.);
    float f=enamel?.0204:.035;
    float coat=f+(1.-f)*fifth(1.-clamp(dot(polished,v),0.,1.));
    vec3 cr=reflect(-v,polished);
    float streak=cr.y-.27*cr.z+.18*(cr.x+yaw);
    float sheen=softbox(streak-.52,.039,.003)+.8*softbox(streak+.247,.017,.002);
    sheen+=softbox(cr.x+.48*cr.z-.462+yaw,.014,.003);
    vec3 glaze=textureLod(env,.5+.463*cr.xy,1.02+oil).rgb;
    vec3 specular=glaze*glaze+6.92*sheen*sheen*vec3(.92,.97,1.);
    vec3 tint=mix(vec3(1.),interference*1.36+.23,oil);
    c=mix(c,c*(1.-coat)+coat*specular*tint,fill);
  }
  if(k==10)c*=.084+1.72*interference*interference;
  if(k==17)c+=vec3(.21,.96,.008)*(.26+.78*nl+flux*.27);
  if(k==9)c=vec3(1.66+.68*flux,.0017,.0004)+.003*c;
  if(leaf)c+=vec3(.006,.031,.009)*(.28+nl);
  c*=clamp(.935-.32*oil+.23*stain+.27*grain,.38,1.24);
  c+=vec3(.0017,.002,.0026);
  return sqrt(max(vec3(0.),c/(1.+.43*c)));
}
`

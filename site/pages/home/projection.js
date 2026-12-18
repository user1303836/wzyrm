function hallSurface(map, occlusion, maps) {
  const values = {
    ...maps,
    negative: { value: 0 },
    frame: { value: map },
    sound: { value: 0 },
    time: { value: 0 },
    displace: { value: 0 },
    pass: { value: 0 },
    distanceField: { value: occlusion },
    floorY: { value: -survey.water },
    surveySize: { value: new T.Vector4(survey.width, survey.height, survey.x, survey.height - survey.y) },
    lens: { value: survey.focus },
    chassis: { value: 0 },
    nativeFrame: { value: 0 },
    opening: { value: 0 },
    dye: { value: 0 },
    family: { value: -1 },
  }
  const vertexShader = `
    attribute vec2 alloy;
    varying vec2 metal;
    varying vec3 fromCamera, faceNormal, ray, point;
    varying float height;
    uniform vec4 surveySize;
    uniform float lens, floorY, negative, time, displace, sound;
    void main() {
      metal = alloy;
      vec3 p = position;
      faceNormal = normal;
      height = p.y - floorY;
      if (negative > .5) {
        p.y = floorY - height;
        faceNormal.y *= -1.;
      }
      ray = vec3(surveySize.zw * -p.z + lens * p.xy, -p.z);
      float k = displace * smoothstep(.1,3.,height);
      if (alloy.x > .5 && alloy.x < 4.5) {
        float flex = .012 + .055 * sound;
        p.xy += k * flex * vec2(sin(time*.6 + p.z*.77 + alloy.y*22.), cos(time*.5 + p.z*.31 + alloy.y*12.));
      }
      point = p;
      fromCamera = p - cameraPosition;
      gl_Position = projectionMatrix * viewMatrix * vec4(p,1.);
    }`
  const fragmentShader = `
    ${layeredMetal}
    uniform sampler2D frame, distanceField;
    uniform int family;
    uniform vec4 surveySize;
    uniform float pass, negative, displace, sound, dye, time, nativeFrame,chassis,opening;
    varying vec2 metal;
    varying vec3 fromCamera, faceNormal, ray, point;
    varying float height;
    vec2 repeatMirrored(vec2 x) { return 1.-abs(mod(x,2.)-1.); }
    float strip(float x, float centre, float size, float slope) {
      return 1. - smoothstep(size,size+slope,abs(x-centre));
    }
    vec3 plate(vec3 n, vec3 v, vec2 image, float alloy) {
      vec3 r = reflect(v,n);
      float grit = metal.y;
      float u = r.x*.49+.5;
      float y = .5+.5*r.y;
      vec2 uv = vec2(u,y);
      vec3 glass = texture2D(frame,uv,2.6).rgb;
      vec3 silver = vec3(.017,.02,.026);
      silver += vec3(.62,.7,.85)*pow(max(r.y,.0),2.2)*.59;
      float s = r.y*.85 - .37*r.x + .19*r.z;
      silver += vec3(.89,.92,.98)*(strip(s,.31,.048,.024)+strip(s,-.56,.008,.013)*.83);
      silver += vec3(.69,.78,.97)*(strip(s,.46,.063,.12)*.51+strip(s,-.64,.019,.071)*.41);
      silver *= .28+1.29*glass;
      silver += glass*glass*.82;
      silver += vec3(.68,.85,1.)*strip(r.z-.29*r.y,.7,.025,.032);
      if(alloy < .5) {
        silver += vec3(.9,.97,1.) * strip(.88*r.x + .27*r.y,.21,.044,.04);
        silver *= .67+.22*grit;
      } else if (alloy < 1.5) {
        silver *= (grit*.94+.36);
      } else if(alloy < 2.5) {
        silver*=.15;
      } else if(alloy < 3.5) {
        silver = silver*vec3(.47,.64,.96) + vec3(.02,.067,.165);
      } else if(alloy < 4.5) {
        silver = silver*vec3(.52,.19,.04) + vec3(.16,.037,.002);
      } else {
        vec2 uv2 = repeatMirrored(image * vec2(2.18,2.5)+vec2(.43,.66));
        silver = texture2D(frame,uv2,1.5).rgb * vec3(.21,.237,.26);
      }
      return silver;
    }
    void main() {
      if(section.w>0.&&covered(point))discard;
      float depth = log2(max(1.,ray.z)) / 7.;
      if (pass > .5) {
        gl_FragColor = vec4(depth,depth,depth,1.);
        return;
      }
      if(opening>.008 && metal.x>4.5) discard;
      if(chassis>.5) {
        vec3 base = negative>.5 ? vec3(.055,.19,.47) : vec3(.067,.36,1.);
        float depth=length(fromCamera);
        float k=metal.x<.5?.64:.29;
        float light=metal.y>.89?.88:k;
        if(metal.x>3.5 && metal.x<4.5) base=vec3(.99,.162,.026);
        if(metal.x>4.5) light=.075;
        vec3 steel=mix(base,vec3(.95,.98,1.),.54*step(.77,metal.y));
        gl_FragColor=vec4(steel*light*(.32+1.41*exp(-depth*.087))*(1.+sound*.47),1.);
        return;
      }
      if(nativeFrame > .5 && displace==.0) {
        gl_FragColor = texelFetch(frame,ivec2(gl_FragCoord.xy),0);
        return;
      }
      vec2 uv = (ray.xy / max(.0001,ray.z)) / surveySize.xy;
      vec3 photo = texture2D(frame,repeatMirrored(uv)).rgb;
      float inside = min(min(uv.x,1.-uv.x),min(uv.y,1.-uv.y));
      if (displace<.00001 && inside>=0.) {
        gl_FragColor = vec4(photo,1.);
        return;
      }
      vec3 v = normalize(fromCamera);
      vec3 n = normalize(faceNormal);
      vec3 metalColor = plate(n,v,uv,metal.x);
      float close=max(magnification,.58*(1.-smoothstep(.24,5.,length(fromCamera))))*smoothstep(.0,.23,displace);
      if(close>.01) {
        float kind=metal.x<.5?14.:metal.x<1.5?15.:metal.x<2.5?1.:metal.x<4.5?metal.x:5.;
        metalColor=mix(metalColor,finishLayer(frame,point,n,-v,kind,metal.y,.5,time,sound),close);
      }
      float z = texture2D(distanceField,clamp(uv,0.,1.)).r;
      float hidden = smoothstep(.007,.027,depth-z) * smoothstep(.0,.23,displace);
      float behind = 1.-smoothstep(-.22,.0,inside);
      float shift = clamp(1.-dot(normalize(vec3(point.xy,-ray.z)),v),.0,1.);
      float grazing = pow(1.-clamp(abs(dot(n,v)),0.,1.),3.);
      float fade = min(1.,max(max(hidden,behind), .42*sqrt(displace)+sqrt(shift)*1.34));
      fade=max(fade,magnification);
      if(metal.x>4.5) fade=mix(fade,1.,displace*.74);
      vec3 color = mix(photo,metalColor,fade);
      color += displace * grazing * vec3(.083,.09,.108);
      if(negative>.5) color *= mix(vec3(1.),vec3(.59,.66,.78),displace);
      float dark = smoothstep(16.,79.,length(fromCamera));
      color *= 1.-dark*.84*displace;
      if (dye>.0) {
        vec3 stain = family==0? vec3(1.,.066,.002) : family==2 ? vec3(.61,1.,.0) : family==3 ? vec3(.0,.61,.82):vec3(.67,.69,.81);
        float prong = abs(point.z-cameraPosition.z+3.4+sin(point.x*2.1+time)*1.18);
        float edge = (.22+.78*pow(abs(n.y),2.))*strip(metal.y,.72,.037,.07);
        color *= (1.-vec3(.62*dye))+.28*dye*stain;
        color += dye*stain*edge*(.75+sound)*exp(-.053*prong);
      }
      color*=mix(1.,mix(.11,1.,smoothstep(-1.9,0.,inside)),1.-displace);
      if(opening>0.) color=mix(color,metalColor+.24*grazing,opening*.64);
      gl_FragColor = vec4(color,1.);
    }`
  function material(negative) {
    return new T.ShaderMaterial({
      side: T.DoubleSide,
      uniforms: { ...values, negative: { value: negative } },
      vertexShader,
      fragmentShader,
    })
  }
  const base = material(0),
    glass = material(1),
    solid = material(-1)
  return { values, base, glass, solid }
}

function hallCamera(camera, zoom = 1, aspect = survey.width / survey.height, expand = 0) {
  const { width, height, x, y, focus } = survey
  const n = camera.near
  const fullHeight = height / zoom
  const fullWidth = fullHeight * aspect
  const left = fullWidth / 2 + (x - width / 2) * (1 - expand)
  const top = fullHeight / 2 + (y - height / 2) * (1 - expand)
  const unit = n / focus
  camera.projectionMatrix.makePerspective(
    -left * unit,
    (fullWidth - left) * unit,
    top * unit,
    -(fullHeight - top) * unit,
    n,
    camera.far,
  )
  camera.projectionMatrixInverse.copy(camera.projectionMatrix).invert()
}

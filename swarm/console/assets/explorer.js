sectionViews.graph=parts=>graphView(parts);
const camera={key:"",x:0,y:0,k:1,fitScale:1,bounds:null,search:"",panel:null,size:""};
const relation={contains:"Contains",depends:"Requires",cause:"Caused by",attempt:"Attempts",observed:"Observed",checkpoint:"Checkpoint"};
function graphScene(parts=readRoute()){
  const w=workIndex(),href=hash(...parts),item=w.nodes.get(href);
  if(!item)return {up:programmeHref(),nodes:[],edges:[],crumbs:[],level:"Graph"};
  const m=item.m;
  const parent=m&&(w.incoming.get(missionHref(m.id))||[]).find(e=>e.kind==="contains");
  const goal=parent?w.nodes.get(parent.from):item.type==="Goal"?item:null;
  const crumbs=[w.programme];
  if(item!==w.programme)crumbs.push(w.roadmap);
  if(goal?.type==="Goal")crumbs.push(goal);
  if(m)crumbs.push(w.nodes.get(missionHref(m.id)));
  if(item.f)crumbs.push(w.nodes.get(frameHref(m.id,item.f.id)));
  if(!crumbs.includes(item))crumbs.push(item);
  let nodes=[];
  const memberMissions=()=>(w.outgoing.get(href)||[]).filter(e=>e.kind==="contains").map(e=>w.nodes.get(e.to)).filter(n=>n.type==="Mission");
  const overview=item===w.programme||item===w.roadmap;
  const grouped=overview&&1+w.goals.length+model.missions.size>=15;
  if(overview){
    nodes=item===w.programme?[w.roadmap,...w.goals]:[...w.roadmapGoals,...w.projectNodes];
    if(!grouped)nodes.push(...entries(model.missions).map(m=>w.nodes.get(missionHref(m.id))));
    else if(item===w.roadmap)nodes.push(...memberMissions());
  }
  else if(w.roadmapGoals.includes(item))nodes=[item,...memberMissions()];
  else if(item.type==="Mission")nodes=[...w.nodes.values()].filter(n=>n.m===m&&["Todo","Gate","Human action","Observation","Decision"].includes(n.type));
  else{
    const links=[...(w.incoming.get(href)||[]),...(w.outgoing.get(href)||[])];
    nodes=[...new Set([item,...links.map(e=>w.nodes.get(e.from===href?e.to:e.from))])];
  }
  const visible=new Set(nodes.map(n=>n.href));
  let edges=w.edges.filter(e=>visible.has(e.from)&&visible.has(e.to));
  if(item===w.programme)edges=edges.filter(e=>e.from!==w.roadmap.href||!(w.incoming.get(e.to)||[]).some(a=>a.kind==="depends"&&visible.has(a.from)));
  return {item,nodes,edges,crumbs,grouped,up:crumbs.at(-2)?.href||programmeHref(),level:item.type};
}
// Place a DAG in dependency order. A layer is centred on the widest row.
// Portrait uses top-to-bottom flow. Malformed cycles still get a visible row.
function graphLayoutFor(nodes,edges,portrait,mini=false){
  const width=mini?138:portrait?152:198,height=mini?46:68;
  const crossGap=mini?14:20,flowGap=mini?30:portrait?38:64;
  const depth=new Map(),remaining=new Map(nodes.map(n=>[n.href,0])),next=new Map();
  for(const e of edges){
    remaining.set(e.to,remaining.get(e.to)+1);
    if(!next.has(e.from))next.set(e.from,[]);
    next.get(e.from).push(e.to);
  }
  const queue=nodes.filter(n=>!remaining.get(n.href)).map(n=>n.href);
  for(let i=0;i<queue.length;i++){
    const from=queue[i];
    for(const to of next.get(from)||[]){
      depth.set(to,Math.max(depth.get(to)||0,(depth.get(from)||0)+1));
      remaining.set(to,remaining.get(to)-1);
      if(!remaining.get(to))queue.push(to);
    }
  }
  const layers=[];
  for(const n of nodes)(layers[depth.get(n.href)||0]??=[]).push(n);
  const pos=new Map();
  if(portrait){
    // Wide prerequisite layers wrap in reading order on a narrow stage.
    const cols=Math.min(mini?3:2,Math.max(1,...layers.map(l=>l.length)));
    let top=0;
    for(const layer of layers){
      layer.forEach((n,i)=>{
        const row=Math.floor(i/cols),rowSize=Math.min(cols,layer.length-row*cols);
        pos.set(n.href,{x:(i%cols+(cols-rowSize)/2)*(width+crossGap),y:top+row*(height+crossGap)});
      });
      top+=Math.ceil(layer.length/cols)*(height+crossGap)+flowGap-crossGap;
    }
    return {pos,width,height,portrait,w:cols*(width+crossGap)-crossGap,h:Math.max(height,top-flowGap)};
  }
  const max=Math.max(1,...layers.map(l=>l.length));
  layers.forEach((layer,d)=>layer.forEach((n,i)=>{
    pos.set(n.href,{x:d*(width+flowGap),y:(i+(max-layer.length)/2)*(height+crossGap)});
  }));
  return {pos,width,height,portrait,w:Math.max(1,layers.length)*(width+flowGap)-flowGap,h:max*(height+crossGap)-crossGap};
}
function wire(e,layout,mini){
  const a=layout.pos.get(e.from),b=layout.pos.get(e.to),{width:w,height:h,portrait}=layout;
  let d;
  if(portrait){
    const x=a.x+w/2,y=a.y+h,tx=b.x+w/2,ty=b.y,mid=(y+ty)/2;
    d=`M${x} ${y} C${x} ${mid} ${tx} ${mid} ${tx} ${ty-2}`;
  }else{
    const x=a.x+w,y=a.y+h/2,tx=b.x,ty=b.y+h/2,mid=(x+tx)/2;
    d=`M${x} ${y} C${mid} ${y} ${mid} ${ty} ${tx-2} ${ty}`;
  }
  return `<path class="wire ${e.kind}" d="${d}" marker-end="url(#${mini?"mini":"map"}-arrow)"><title>${esc(relation[e.kind])}</title></path>`;
}
function arrowDef(prefix){
  return `<defs><marker id="${prefix}-arrow" viewBox="0 0 6 6" refX="5" refY="3" markerWidth="5" markerHeight="5" orient="auto"><path d="M0 0L6 3L0 6" fill="var(--wire)"/></marker></defs>`;
}
const labelMeasure=document.createElement("canvas").getContext("2d");
function fitLabel(value,width,font,{keepTail=false}={}){
  const text=String(value||"");
  labelMeasure.font=font;
  if(labelMeasure.measureText(text).width<=width)return text;
  const chars=Array.from(text);
  const clipped=n=>keepTail?"…"+chars.slice(chars.length-n).join(""):chars.slice(0,n).join("")+"…";
  let lo=0,hi=chars.length;
  while(lo<hi){
    const mid=Math.ceil((lo+hi)/2);
    if(labelMeasure.measureText(clipped(mid)).width<=width)lo=mid;else hi=mid-1;
  }
  return clipped(lo);
}
function nodeDrawing(n,layout,mini,selected,href=n.href){
  const {x,y}=layout.pos.get(n.href),{width,height}=layout;
  const state=nodeStateLabel(n);
  const label=mini?(n.score?`Score ${n.score.value}`:n.id):n.type+" · "+state;
  const duration=Number.isFinite(n.duration)?fmtSeconds(n.duration):"";
  const score=n.score?`Score ${n.score.value}`:"";
  const meta=[score,n.owner,duration].filter(Boolean).join(" · ")||n.id;
  const badge=!mini&&n.type==="Goal"?count(n.missionCount,"mission"):"";
  const badgeWidth=badge?badge.length*6+10:0;
  const tip=[n.title,state,badge,score,n.owner,duration].filter(Boolean).join(" · ");
  return `<a href="${esc(href)}" data-kind="${esc(n.type)}" class="map-node sw-${esc(n.state)}${selected?" picked":""}" transform="translate(${x} ${y})" aria-label="${esc([n.title,n.type,state,badge].filter(Boolean).join(" · "))}"><title>${esc(tip)}</title>
    ${n.type==="Note"?`<path class="node-box" d="M0 0H${width-14}l14 14v${height-14}H0z M${width-14} 0v14h14"/>`:
      `<rect class="node-box" width="${width}" height="${height}" rx="${n.type==="Goal"?17:7}"/>`}<circle class="node-dot" cx="12" cy="13" r="3.3"/>
    <text class="node-id" x="21" y="16">${esc(fitLabel(label.toUpperCase(),width-30,"9px monospace"))}</text><text class="node-title" x="10" y="${mini?34:37}">${esc(fitLabel(n.title,width-19,"600 12px Inter, sans-serif"))}</text>
    ${mini?"":`<text class="node-meta" x="10" y="55">${esc(fitLabel(meta,width-19-badgeWidth,"9.5px monospace"))}</text>`}
    ${badge?`<g class="mission-count" transform="translate(${width-8-badgeWidth} 43)"><rect width="${badgeWidth}" height="17" rx="8"/><text x="${badgeWidth/2}" y="12" text-anchor="middle">${badge}</text></g>`:""}</a>`;
}
function graphMini(legacy=false){
  const w=workIndex();
  let goals=legacy?entries(model.objectives).map(o=>({id:o.id,title:o.title,href:roadmapHref(o.id),state:objectiveState(o),type:"Goal"})):w.goals;
  if(!goals.length)return empty("No goals published.");
  const goalLinks=new Set(goals.map(g=>g.href));
  let links=legacy?entries(model.objectives).flatMap(o=>(o.requires||[]).map(id=>({from:roadmapHref(id),to:roadmapHref(o.id),kind:"depends"}))):
    w.edges.filter(e=>e.kind==="depends"&&goalLinks.has(e.to)&&goalLinks.has(e.from));
  // A small preview shows the final goals and their immediate prerequisites.
  if(!legacy&&goals.length>6){
    const parents=new Set(links.map(e=>e.from));
    const targets=new Set(goals.filter(g=>!parents.has(g.href)).map(g=>g.href));
    links=links.filter(e=>targets.has(e.to));
    const visible=new Set([...targets,...links.map(e=>e.from)]);
    goals=goals.filter(g=>visible.has(g.href));
  }
  const l=graphLayoutFor(goals,links,!legacy&&goals.length<=4,true);
  const narrow=matchMedia("(max-width:680px)").matches;
  if(narrow){
    l.width=105;l.height=39;
    for(const p of l.pos.values()){p.x*=.72;p.y*=.8}
    l.w=(l.w-138)*.72+l.width;l.h=(l.h-46)*.8+l.height;
  }
  const glyphs=goals.map(n=>{
    const href=legacy?hash("roadmap",n.id):n.href;
    if(!narrow)return nodeDrawing(n,l,true,false,href);
    const p=l.pos.get(n.href),words=n.title.split(/\s+/);
    let first=words.shift()||n.id;
    while(words.length&&first.length+words[0].length<15)first+=" "+words.shift();
    const lines=[first,n.score?`Score ${n.score.value}`:words.join(" ")].filter(Boolean);
    return `<a href="${esc(href)}" class="map-node sw-${esc(n.state)}" transform="translate(${p.x} ${p.y})"><title>${esc(n.title+" · "+nodeStateLabel(n))}</title>
      <rect class="node-box" width="105" height="39" rx="5"/><circle class="node-dot" cx="8" cy="10" r="2.5"/>
      ${lines.map((line,i)=>`<text class="preview-title" x="14" y="${14+i*14}">${esc(fitLabel(line,87,"580 11.5px Inter, sans-serif"))}</text>`).join("")}</a>`;
  }).join("");
  return `<svg class="preview-map" viewBox="-12 -10 ${l.w+24} ${l.h+20}" aria-label="Goal dependencies">${arrowDef("mini")}${links.map(e=>wire(e,l,true)).join("")}${glyphs}</svg>`;
}
function mapPanel(n){
  const w=workIndex(),incoming=w.incoming.get(n.href)||[],outgoing=w.outgoing.get(n.href)||[];
  const related=[...incoming.map(e=>[e.from,({contains:"Parent",attempt:"Todo",observed:"Observed on",checkpoint:"Todo"})[e.kind]||relation[e.kind]]),
    ...outgoing.map(e=>[e.to,({depends:"Unlocks",cause:"Caused",attempt:"Attempt"})[e.kind]||relation[e.kind]])];
  const output=n.a?.output;
  const evidence=(n.results||[]).map(r=>[r.title,r.detail]);
  if(output){
    for(const [key,label] of [["text","Report"],["stdout","Standard output"],["stderr","Standard error"]])if(output[key])evidence.push([label,output[key]]);
    for(const c of output.tool_calls||[])evidence.push([c.name,[c.input,c.output,c.error].filter(Boolean).join("\n")]);
  }
  if(n.a?.error)evidence.push(["Error",n.a.error]);
  const logs=n.m?.events.filter(e=>e.kind==="run.log"&&(n.a?e.run===n.a.run_key:e.frame===n.f?.id))||[];
  if(logs.length)evidence.push(["Latest update",logs.at(-1).text]);
  const cause=incoming.find(e=>e.kind==="cause");
  const why=n.why||(cause?w.nodes.get(cause.from)?.why:"")||n.m?.brief||"No reason recorded.";
  return `<aside class="node-panel" id="node-panel" data-keep-scroll aria-label="Node details">
    <div class="detail-cap"><span>${icon(typeIcon[n.type],15)} ${esc(n.type)} details</span><button class="tool-square" data-map="details" aria-label="Close node details">${icon("drop",16)}</button></div>
    <h2>${esc(n.title)}</h2><code>${esc(n.id)}</code><dl class="facts"><dt>State</dt><dd>${workChip(n)}</dd>${n.a?`<dt>Tokens</dt><dd>${attemptTokens(n.a)}</dd>`:""}${n.score?`<dt>Score</dt><dd>${esc(n.score.value)} ${esc(n.score.metric||"")}</dd>`:""}${n.owner?`<dt>Owner</dt><dd>${esc(n.owner)}</dd>`:""}${Number.isFinite(n.duration)?`<dt>Duration</dt><dd>${fmtSeconds(n.duration)}</dd>`:""}</dl>
    ${n.a?outlineLink(runPageHref(n.a),"Open run"):""}
    <h3>Why</h3><p>${esc(why)}</p>${originLink(n.caused_by)}${cause?outlineLink(cause.from,w.nodes.get(cause.from).title):""}
    <h3>Output</h3>${evidence.map(([label,body])=>`<strong class="output-label">${esc(label)}</strong><pre>${esc(body)}</pre>`).join("")||"<p>No output recorded.</p>"}
    ${related.length?`<h3>Related nodes</h3><ul>${related.map(([href,label])=>`<li><a href="${esc(href)}"><small>${esc(label)}</small>${esc(w.nodes.get(href).title)} ${icon("chevron",12)}</a></li>`).join("")}</ul>`:""}</aside>`;
}
function graphView(parts){
  const s=graphScene(parts),n=s.item;
  if(!n&&PROJECT&&!projectGraph&&parts[1]==="@project")return hero("Work graph","")+"<!--error-->"+loading("the project graph");
  if(!n)return hero("Node unavailable","This node is missing from the current snapshot.")+outlineLink(programmeHref(),"Programme");
  const key=n.href,portrait=matchMedia("(max-width:680px)").matches,l=graphLayoutFor(s.nodes,s.edges,portrait);
  if(camera.key!==key){camera.key=key;camera.size="";camera.search="";camera.panel=["Todo","Attempt","Observation","Decision","Goal","Note","Gate","Human action"].includes(n.type)}
  camera.bounds=l;
  const crumbs=s.crumbs.map((c,i)=>i===s.crumbs.length-1?`<b aria-current="page">${esc(c.id==="programme"?"Programme":c.title)}</b>`:outlineLink(c.href,c.id==="programme"?"Programme":c.title)).join("");
  const mini=s.nodes.map(node=>{const p=l.pos.get(node.href);return `<rect class="mini-node sw-${esc(node.state)}" x="${p.x}" y="${p.y}" width="${l.width}" height="${l.height}" rx="5"/>`}).join("");
  const svg=`<svg id="map-svg" ${s.grouped?"data-grouped":""} tabindex="0" aria-label="Interactive ${esc(s.level)} graph">${arrowDef("map")}<g id="map-world">${s.edges.map(e=>wire(e,l,false)).join("")}${s.nodes.map(a=>nodeDrawing(a,l,false,a===n)).join("")}</g></svg>`;
  return `<div class="page-title"><div><div class="overline">${icon("graph",13)} Work graph</div><h1>${esc(n===workIndex().programme?"Programme":n.title)}</h1></div><button class="soft-btn" data-map="details" aria-expanded="${camera.panel}">${icon("book",15)} Details</button></div>
    <div class="map-card"><div class="map-bar"><nav class="map-crumbs" aria-label="Graph breadcrumb">${crumbs}</nav><div class="map-search"><label>${icon("search",14)}<input id="map-search" type="search" data-search autocomplete="off" placeholder="Find a node" aria-label="Find a node"><kbd>/</kbd></label><div id="map-results" hidden></div></div></div>
    <div class="map-body${camera.panel?" inspecting":""}"><div class="map-stage"><div class="stage-label">${esc(s.level)} view <span>· ${count(s.nodes.length,"node")}</span></div>${s.nodes.length?svg:empty("No nodes in this scope yet.")}
    <div class="map-buttons"><button data-map="out" aria-label="Zoom out">−</button><output id="map-scale"></output><button data-map="in" aria-label="Zoom in">+</button><button data-map="fit" title="Fit to screen (0)">Fit</button></div>
    <svg id="minimap" viewBox="-20 -20 ${l.w+40} ${l.h+40}" aria-label="Minimap">${mini}<rect id="mini-window" fill="none" stroke="var(--accent)" vector-effect="non-scaling-stroke"/></svg></div>
    ${camera.panel?mapPanel(n):""}</div><div class="map-legend"><span><i></i>Dependency →</span><span><i class="dashed"></i>Containment</span><span><i class="causal"></i>Cause →</span><span class="gesture-hint">Drag to pan · Pinch or scroll to zoom</span></div></div>`;
}
const clampZoom=k=>Math.min(4,Math.max(.015,k));
function paintCamera(){
  const svg=document.getElementById("map-svg");
  if(!svg)return;
  const {x,y,k}=camera;
  document.getElementById("map-world").setAttribute("transform",`translate(${x} ${y}) scale(${k})`);
  svg.classList.toggle("overview-scale",k<.60);
  document.getElementById("map-scale").textContent=Math.round(k*100)+"%";
  const viewport=document.getElementById("mini-window"),l=camera.bounds;
  const left=Math.max(-17,-x/k),top=Math.max(-17,-y/k);
  for(const [a,v] of Object.entries({x:left,y:top,width:Math.max(0,Math.min(l.w+17,(svg.clientWidth-x)/k)-left),height:Math.max(0,Math.min(l.h+17,(svg.clientHeight-y)/k)-top)}))viewport.setAttribute(a,v);
}
function zoomAt(factor,px,py){
  const k=clampZoom(camera.k*factor),ratio=k/camera.k;
  camera.x=px-(px-camera.x)*ratio;camera.y=py-(py-camera.y)*ratio;camera.k=k;
  paintCamera();
  const svg=document.querySelector("#map-svg[data-grouped]");
  if(svg&&factor>1&&k>=camera.fitScale*1.6){
    const box=svg.getBoundingClientRect();
    const goal=document.elementFromPoint(box.left+px,box.top+py)?.closest('#map-world [data-kind="Goal"]');
    if(goal){insight.dragging=false;location.hash=goal.getAttribute("href")}
  }
}
function graphControl(action){
  if(action==="details"){camera.panel=!camera.panel;camera.size="";render();return}
  const svg=document.getElementById("map-svg");
  if(!svg)return;
  const w=svg.clientWidth,h=svg.clientHeight,l=camera.bounds;
  if(action==="fit"){
    camera.k=Math.min(1.45,clampZoom(Math.min((w-26)/l.w,(h-(camera.panel&&l.portrait?72:100))/l.h)));
    camera.fitScale=camera.k;
    camera.x=(w-l.w*camera.k)/2;camera.y=(h-l.h*camera.k)/2;
    paintCamera();
  }else{
    // Keep the centre of the visible stage fixed, including after scrolling.
    const box=svg.getBoundingClientRect();
    const cx=(Math.max(0,box.left)+Math.min(innerWidth,box.right))/2;
    const cy=(Math.max(0,box.top)+Math.min(innerHeight,box.bottom))/2;
    const centre=new DOMPoint(cx,cy).matrixTransform(svg.getScreenCTM().inverse());
    zoomAt(action==="in"?1.25:.8,centre.x,centre.y);
  }
}
function searchMap(){
  const input=document.getElementById("map-search"),box=document.getElementById("map-results");
  if(!input||!box)return;
  camera.search=input.value;
  const q=input.value.trim().toLowerCase();box.hidden=!q;
  if(!q)return;
  const hits=[...workIndex().nodes.values()].filter(n=>[n.title,n.id,n.owner,n.type,n.state].join(" ").toLowerCase().includes(q)).slice(0,12);
  box.innerHTML=hits.map(n=>`<a href="${esc(n.href)}"><small>${esc(n.type)} · ${esc(n.m?.id||n.id)}</small>${esc(n.title)}</a>`).join("")||empty("No matching node.");
}
let mapResize;
function bindExplorer(){
  const svg=document.getElementById("map-svg"),input=document.getElementById("map-search");
  mapResize?.disconnect();
  if(!input)return;
  input.value=camera.search;searchMap();
  input.oninput=searchMap;
  input.onkeydown=e=>{
    if(e.key==="Enter"){const hit=document.querySelector("#map-results a");if(hit){location.hash=hit.hash;input.value="";searchMap()}}
    if(e.key==="Escape"){input.value="";searchMap();input.blur()}
  };
  if(!svg)return;
  const size=()=>{
    if(!svg.isConnected)return;
    const key=[svg.clientWidth,svg.clientHeight,camera.bounds.w,camera.bounds.h].join("/");
    if(camera.size===key){paintCamera();return}
    camera.size=key;graphControl("fit");
    const l=camera.bounds,selected=l.pos.get(camera.key);
    if(l.portrait&&!camera.panel&&camera.k<.8){
      camera.k=Math.min(1,(svg.clientWidth-24)/l.w);
      camera.x=(svg.clientWidth-l.w*camera.k)/2;
      camera.y=42;
      paintCamera();
    }
    if(l.portrait&&camera.panel&&selected&&camera.k<.74){
      camera.k=.88;
      camera.x=svg.clientWidth/2-(selected.x+l.width/2)*camera.k;
      camera.y=svg.clientHeight/2-(selected.y+l.height/2)*camera.k;
      paintCamera();
    }
  };
  size();mapResize=new ResizeObserver(size);mapResize.observe(svg);
  const point=e=>{const r=svg.getBoundingClientRect();return {x:e.clientX-r.left,y:e.clientY-r.top}};
  svg.onwheel=e=>{e.preventDefault();const p=point(e);zoomAt(Math.exp(-Math.max(-120,Math.min(120,e.deltaY))*.003),p.x,p.y)};
  const pts=new Map();
  let dragged=false;
  svg.onpointerdown=e=>{
    if(e.button!==0)return;
    if(!pts.size)dragged=false;
    pts.set(e.pointerId,point(e));insight.dragging=true;
    (e.target.closest("a")||svg).setPointerCapture(e.pointerId);
  };
  svg.onpointermove=e=>{
    if(!pts.has(e.pointerId))return;
    const p=point(e),old=pts.get(e.pointerId);
    if(!dragged&&pts.size===1&&Math.hypot(p.x-old.x,p.y-old.y)<4)return;
    dragged=true;
    const other=[...pts].find(([id])=>id!==e.pointerId)?.[1];
    if(other){
      const a=Math.hypot(old.x-other.x,old.y-other.y),b=Math.hypot(p.x-other.x,p.y-other.y);
      if(a>0&&b>0){zoomAt(b/a,(old.x+other.x)/2,(old.y+other.y)/2);camera.x+=(p.x-old.x)/2;camera.y+=(p.y-old.y)/2}
    }else{camera.x+=p.x-old.x;camera.y+=p.y-old.y}
    pts.set(e.pointerId,p);paintCamera();
  };
  const end=e=>{pts.delete(e.pointerId);if(!pts.size){insight.dragging=false;if(insight.pending)setTimeout(renderSoon,60)}};
  svg.onpointerup=end;svg.onpointercancel=end;
  svg.addEventListener("click",e=>{if(dragged){e.preventDefault();dragged=false}},true);
  document.getElementById("minimap").onclick=e=>{
    const m=e.currentTarget,p=new DOMPoint(e.clientX,e.clientY).matrixTransform(m.getScreenCTM().inverse());
    camera.x=svg.clientWidth/2-p.x*camera.k;camera.y=svg.clientHeight/2-p.y*camera.k;paintCamera();
  };
}
document.addEventListener("click",e=>{
  const b=e.target.closest("[data-map]");
  if(b)graphControl(b.dataset.map);
  const input=document.getElementById("map-search");
  if(input&&!e.target.closest(".map-search")&&input.value){input.value="";searchMap()}
});
sectionLoaders.graph=async parts=>{
  if(model.source!=="daemon")return;
  const [m,f]=parts.slice(1,3);
  const local=m&&f&&!["@roadmap","@project"].includes(m)?getJSON("/console/v1/attempts?"+new URLSearchParams({mission:m,action:f})):null;
  const [,focused]=await Promise.all([mxLoadAttempts(),local,PROJECT&&readProjectGraph()]);
  insight.aux.graph=focused?{mission:m,frame:f,attempts:focused.attempts||[]}:null;
  insight.data.graph=[mxSig(),projectGraph?.rev];
};

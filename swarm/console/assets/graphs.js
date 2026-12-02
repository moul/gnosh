// ---------------------------------------------------------------- Graph
// Graph explorer and Metrics views, moved out of insight.js; this file and
// overview.js own every chart. Globals here are prefixed gx (explorer) and
// mx (metrics data), plus layout, graphView, bindExplorer, metricsView and
// metricsRange.
sectionViews.graph=p=>graphView(p);
sectionViews.metrics=p=>metricsView(p);

// ---------------------------------------------------------------- Shared data
// mxJournal is a client-side tail of /console/v1/history, read incrementally
// with after=<head>, so the burndown and the overview ticker share one copy.
const mxJournal={head:0,entries:[],error:""};
const mxAt=s=>s?Date.parse(s):NaN;
async function mxLoadJournal(){
  try{
    let b=await getJSON("/console/v1/history?"+new URLSearchParams({after:String(mxJournal.head)}));
    if(b.head<mxJournal.head){mxJournal.head=0;mxJournal.entries=[];b=await getJSON("/console/v1/history?after=0");}
    const fresh=(b.entries||[]).filter(e=>e.rev>mxJournal.head);
    if(fresh.length)mxJournal.entries=mxJournal.entries.concat(fresh).slice(-20000);
    mxJournal.head=fresh.length?Math.max(fresh[fresh.length-1].rev,mxJournal.head):Math.max(mxJournal.head,b.head||0);
    mxJournal.error="";
  }catch(e){mxJournal.error=String(e.message||e)}
}
// mxLoadAttempts stores /console/v1/attempts into insight.data.attempts; a
// failure is kept in insight.data.attemptsError so the other charts still draw.
async function mxLoadAttempts(){
  try{insight.data.attempts=await getJSON("/console/v1/attempts?limit=2000");insight.data.attemptsError="";}
  catch(e){insight.data.attemptsError=String(e.message||e)}
}
// mxSig changes whenever the attempts or the journal tail change, so
// refreshInsight sees a difference and renders (live durations included).
function mxSig(){
  const a=insight.data.attempts,list=a?.attempts||[];
  return [a?.head,list.length,list.some(x=>x.outcome==="running")?a.now:"",mxJournal.head,insight.data.attemptsError,mxJournal.error].join("|");
}
sectionLoaders.metrics=async()=>{
  const [m]=await Promise.all([getJSON("/console/v1/metrics"),mxLoadAttempts(),mxLoadJournal()]);
  insight.data.metrics={...m,_sig:mxSig()};
};
sectionLoaders.graph=async()=>{await mxLoadAttempts();insight.data.graph=mxSig();};

// ---------------------------------------------------------------- Layout
// Layers a DAG by longest path from its sources; returns {id:{x,y}}.
function layout(ids,deps){
  const level={},visit=(id,seen=new Set())=>{
    if(level[id]!==undefined)return level[id];
    if(seen.has(id))return 0;seen.add(id);
    return level[id]=Math.max(-1,...(deps[id]||[]).filter(d=>ids.includes(d)).map(d=>visit(d,seen)))+1;
  };
  ids.forEach(id=>visit(id));
  const cols={},pos={};
  ids.forEach(id=>(cols[level[id]]??=[]).push(id));
  Object.entries(cols).forEach(([lv,col])=>col.forEach((id,i)=>pos[id]={x:60+Number(lv)*250,y:60+i*110+(Number(lv)%2)*20}));
  return pos;
}
// gxRoadmap is the roadmap as a graph of missions: objectives order them.
function gxRoadmap(){
  const owner={};
  for(const o of model.objectives.values())for(const m of o.missions||[])owner[m]=o;
  const ids=[...model.missions.keys()],deps={};
  for(const id of ids)deps[id]=(owner[id]?.requires||[]).flatMap(r=>model.objectives.get(r)?.missions||[]).filter(d=>d!==id);
  const pos=layout(ids,deps);
  const nodes=ids.map(id=>{const m=model.missions.get(id),fr=[...m.frames.values()];return {id,x:pos[id].x,y:pos[id].y,title:m.title||id,sub:`${owner[id]?.id||""} · ${fr.filter(f=>f.state==="done").length}/${fr.length} todos`,state:missionState(m),href:hash("graph",id),attempts:0}});
  const edges=ids.flatMap(id=>deps[id].map(d=>({from:d,to:id,kind:"dep"})));
  return {nodes,edges,deps};
}
// gxAttempts groups the loaded attempts by "mission/action".
function gxAttempts(){
  const by=new Map();
  for(const a of insight.data.attempts?.attempts||[]){const k=a.mission+"/"+a.action;if(!by.has(k))by.set(k,[]);by.get(k).push(a);}
  return by;
}
// gxCritical finds the heaviest chain through deps (id -> predecessors).
function gxCritical(ids,deps,weight){
  const memo=new Map(),prev=new Map(),stack=new Set();
  const best=id=>{
    if(memo.has(id))return memo.get(id);
    if(stack.has(id))return 0;
    stack.add(id);
    let b=0,p=null;
    for(const d of deps[id]||[]){if(!ids.has(d)||d===id)continue;const v=best(d);if(v>b){b=v;p=d;}}
    stack.delete(id);
    const total=b+weight(id)+1e-6;memo.set(id,total);prev.set(id,p);return total;
  };
  let end=null,max=-1;
  for(const id of ids){const v=best(id);if(v>max){max=v;end=id;}}
  const path=[];
  for(let c=end;c!=null&&path.length<=ids.size;c=prev.get(c))path.push(c);
  const edges=new Set();
  for(let i=0;i+1<path.length;i++)edges.add(path[i+1]+">"+path[i]);
  return {nodes:new Set(path),edges,total:max,len:path.length};
}

// ---------------------------------------------------------------- Explorer
// gxState survives render(): the search text and the critical-path toggle.
const gxState={q:"",crit:true,bounds:null,fitKey:null};
const gxStates=["open","active","done","blocked","waiting","failed","dropped"];
const gxClamp=k=>Math.min(3,Math.max(.12,k));
function gxApply(){
  const g=document.getElementById("explorer-g"),v=insight.view;
  if(g)g.setAttribute("transform",`translate(${v.x} ${v.y}) scale(${v.k})`);
}
function gxFit(){
  const b=gxState.bounds,v=insight.view;
  if(!b)return;
  const pad=36,k=Math.min(1.5,gxClamp(Math.min((1200-2*pad)/Math.max(1,b.w),(560-2*pad)/Math.max(1,b.h))));
  v.k=k;v.x=(1200-b.w*k)/2-b.x*k;v.y=(560-b.h*k)/2-b.y*k;
}
function gxZoom(f,px=600,py=280){
  const v=insight.view,k=gxClamp(v.k*f);
  v.x=px-(px-v.x)*k/v.k;v.y=py-(py-v.y)*k/v.k;v.k=k;gxApply();
}
function graphView(parts){
  const mission=model.missions.get(parts[1]);
  const head=hero("Graph explorer",mission?`${mission.title}: its todos, their dependencies and the parallel branches. Drag or pinch to pan and zoom, search to highlight, click a todo for its execution detail.`:"The roadmap as a graph of graphs: objectives order the missions; click a mission to open its subgraph.")+"<!--error-->";
  const att=gxAttempts(),now=mxAt(insight.data.attempts?.now)||Date.now();
  let nodes=[],edges=[],deps={},weight,byDuration=false;
  if(!mission){
    ({nodes,edges,deps}=gxRoadmap());
    const span={};
    for(const a of insight.data.attempts?.attempts||[]){
      const s=mxAt(a.started_at),e=a.ended_at?mxAt(a.ended_at):now;
      if(!Number.isFinite(s))continue;
      const o=span[a.mission]??={s,e};o.s=Math.min(o.s,s);o.e=Math.max(o.e,e);
    }
    byDuration=Object.keys(span).length>0;
    weight=id=>byDuration?(span[id]?(span[id].e-span[id].s)/1000:0):1;
  }else{
    const frames=[...mission.frames.values()],ids=frames.map(f=>f.id);
    frames.forEach(f=>deps[f.id]=f.depends||[]);
    const pos=layout(ids,deps);
    nodes=frames.map(f=>{
      const list=att.get(mission.id+"/"+f.id)||[],last=list[list.length-1];
      return {id:f.id,x:pos[f.id].x,y:pos[f.id].y,title:f.title||f.id,sub:f.id+(last?` · ${last.outcome} ${chartDur(last.duration_seconds)}`:""),state:f.state,href:hash("todo",mission.id,f.id),attempts:list.length,dur:list.reduce((s,a)=>s+(a.duration_seconds||0),0),worker:last?.worker||""};
    });
    frames.forEach(f=>{(f.depends||[]).forEach(d=>edges.push({from:d,to:f.id,kind:"dep"}));if(f.parent&&!(f.depends||[]).includes(f.parent))edges.push({from:f.parent,to:f.id,kind:"parent"});});
    byDuration=nodes.some(n=>n.dur>0);
    const durOf=Object.fromEntries(nodes.map(n=>[n.id,n.dur]));
    weight=id=>byDuration?durOf[id]||0:1;
  }
  const NW=190,NH=62,byId=Object.fromEntries(nodes.map(n=>[n.id,n]));
  if(nodes.length){
    const xs=nodes.map(n=>n.x),ys=nodes.map(n=>n.y),x0=Math.min(...xs),y0=Math.min(...ys);
    gxState.bounds={x:x0-14,y:y0-14,w:Math.max(...xs)+NW-x0+28,h:Math.max(...ys)+NH-y0+28};
  }else gxState.bounds=null;
  const key=parts[1]||"";
  if(insight.view.key!==key||gxState.fitKey!==key){Object.assign(insight.view,{key,x:0,y:0,k:1});gxFit();if(gxState.bounds)gxState.fitKey=key;}
  const v=insight.view,q=gxState.q.trim().toLowerCase();
  const crit=gxState.crit&&nodes.length>1?gxCritical(new Set(nodes.map(n=>n.id)),deps,weight):{nodes:new Set(),edges:new Set(),total:0,len:0};
  const edgeSvg=edges.filter(e=>byId[e.from]&&byId[e.to]).map(e=>{const a=byId[e.from],b=byId[e.to],x1=a.x+NW,y1=a.y+NH/2,x2=b.x,y2=b.y+NH/2,mx=(x1+x2)/2,c=e.kind==="dep"&&crit.edges.has(e.from+">"+e.to);return `<path class="edge ${e.kind}${c?" crit":""}" d="M${x1} ${y1}C${mx} ${y1} ${mx} ${y2} ${x2-4} ${y2}" marker-end="url(#${c?"arrow-crit":"arrow"})"/>`}).join("");
  const nodeSvg=nodes.map(n=>{
    const text=`${n.title} ${n.id} ${n.state} ${n.sub} ${n.worker||""}`.toLowerCase(),hit=!!q&&text.includes(q);
    const tip=`${n.title} (${n.id}): ${n.state}${n.attempts?`, ${count(n.attempts,"attempt")}`:""}${crit.nodes.has(n.id)?", on the critical path":""}`;
    const badge=n.attempts>1?`<g class="gx-badge"><circle cx="${n.x+NW-2}" cy="${n.y+2}" r="12"/><text x="${n.x+NW-2}" y="${n.y+6}" text-anchor="middle">${n.attempts}</text></g>`:"";
    return `<a href="${esc(n.href)}" class="gnode ${esc(n.state)}${crit.nodes.has(n.id)?" crit":""}${hit?" hit":q?" dim":""}" data-q="${esc(text)}"><title>${esc(tip)}</title><rect x="${n.x}" y="${n.y}" width="${NW}" height="${NH}" rx="8"/><text x="${n.x+12}" y="${n.y+24}" class="t">${esc(String(n.title).slice(0,26))}</text><text x="${n.x+12}" y="${n.y+44}" class="s">${esc(String(n.sub).slice(0,30))} · ${esc(n.state)}</text>${badge}</a>`;
  }).join("");
  const crumbs=`<div class="mission-context">${routeLink(["graph"],icon("roadmap",15)+" Roadmap","dep-link")}${mission?` <span class="slash">/</span> <strong>${esc(mission.title)}</strong> ${routeLink(["mem",mission.id],"Open its mem","secondary")}`:""}</div>`;
  const critNote=!gxState.crit?"Critical path hidden":crit.len>1?`Critical path: ${crit.len} ${mission?"todos":"missions"}, ${byDuration?chartDur(crit.total)+(mission?" of attempt time":" of wall time"):"by node count (no attempt duration yet)"}`:"No chain to highlight";
  const bar=`<div class="gx-bar"><input id="gx-search" type="search" placeholder="Search todos, ids, states, workers" value="${esc(gxState.q)}" aria-label="Search the graph" autocomplete="off"><span id="gx-count" class="muted" aria-live="polite"></span><button type="button" class="secondary" data-gx="crit" aria-pressed="${gxState.crit}">${gxState.crit?"Hide":"Show"} the critical path</button><span class="toggle" role="group" aria-label="Zoom"><button type="button" data-gx="out" aria-label="Zoom out" title="Zoom out">${icon("minus",14)}</button><button type="button" data-gx="in" aria-label="Zoom in" title="Zoom in">${icon("plus",14)}</button><button type="button" data-gx="fit" title="Fit the graph">Fit</button></span></div>`;
  const legend=`<div class="legend gx-legend">${gxStates.map(s=>`<span><i style="background:${chartColors[s]}"></i>${esc(states[s])}</span>`).join("")}<span><i class="gx-sw-crit"></i>critical path</span><span><i class="gx-sw-badge">2</i>attempts, when above 1</span><span><span class="gx-sw-edge"></span>depends on</span><span><span class="gx-sw-edge parent"></span>parent frame</span><span class="muted">${esc(critNote)}</span></div>`;
  const body=nodes.length?`<svg id="explorer" class="${q?"searching":""}" viewBox="0 0 1200 560" role="img" aria-label="${mission?"Todo graph of "+esc(mission.id):"Roadmap graph"}"><defs><marker id="arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0L8 4L0 8z" fill="#6e9579"/></marker><marker id="arrow-crit" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0L8 4L0 8z" fill="#2f6db3"/></marker></defs><g id="explorer-g" transform="translate(${v.x} ${v.y}) scale(${v.k})">${edgeSvg}${nodeSvg}</g></svg>`:empty(mission?"This mission has no todo yet: its plan has not been written.":"No mission in the feed yet.");
  return head+crumbs+bar+`<section class="panel graph-panel">${body}${legend}</section>`;
}
function gxSearch(){
  const svg=document.getElementById("explorer"),out=document.getElementById("gx-count");
  if(!svg){if(out)out.textContent="";return;}
  const q=gxState.q.trim().toLowerCase(),nodes=svg.querySelectorAll(".gnode");
  let n=0;
  nodes.forEach(a=>{const hit=!!q&&a.dataset.q.includes(q);a.classList.toggle("hit",hit);a.classList.toggle("dim",!!q&&!hit);if(hit)n++;});
  svg.classList.toggle("searching",!!q);
  if(out)out.textContent=q?`${n} of ${nodes.length} match`:count(nodes.length,"node");
}
// bindExplorer runs after each render of the graph view (client.js).
function bindExplorer(){
  const input=document.getElementById("gx-search");
  if(input&&!input.dataset.bound){
    input.dataset.bound="1";
    // render() restores focus to the new input; keep the caret at the end.
    input.addEventListener("focus",()=>{const n=input.value.length;try{input.setSelectionRange(n,n)}catch{}});
  }
  gxSearch();
  const svg=document.getElementById("explorer");
  if(!svg||svg.dataset.bound)return;
  svg.dataset.bound="1";
  const v=insight.view;
  const toVB=(cx,cy)=>{const m=svg.getScreenCTM();return m?new DOMPoint(cx,cy).matrixTransform(m.inverse()):{x:cx,y:cy}};
  svg.addEventListener("wheel",e=>{e.preventDefault();const p=toVB(e.clientX,e.clientY);gxZoom(e.deltaY<0?1.12:1/1.12,p.x,p.y);},{passive:false});
  // One pointer pans, two pinch; a press that moves less than 5 px stays a click.
  const pts=new Map();let base=null,moved=false;
  const snap=()=>{base={v:{x:v.x,y:v.y,k:v.k},pts:new Map([...pts].map(([id,p])=>[id,{...p}]))}};
  svg.addEventListener("pointerdown",e=>{pts.set(e.pointerId,{x:e.clientX,y:e.clientY});if(pts.size===1)moved=false;snap();});
  svg.addEventListener("pointermove",e=>{
    if(!pts.has(e.pointerId)||!base)return;
    pts.set(e.pointerId,{x:e.clientX,y:e.clientY});
    const ids=[...pts.keys()];
    if(ids.length===1){
      const b=base.pts.get(ids[0]),p=pts.get(ids[0]);
      if(!b)return;
      const dx=p.x-b.x,dy=p.y-b.y;
      if(!moved&&Math.hypot(dx,dy)<5)return;
      if(!moved){moved=true;try{svg.setPointerCapture(e.pointerId)}catch{}}
      const s=svg.getScreenCTM()?.a||1;
      v.x=base.v.x+dx/s;v.y=base.v.y+dy/s;gxApply();
    }else{
      const [a,b]=ids.slice(0,2).map(id=>pts.get(id)),[a0,b0]=ids.slice(0,2).map(id=>base.pts.get(id));
      if(!a0||!b0)return;
      moved=true;
      const k=gxClamp(base.v.k*Math.hypot(b.x-a.x,b.y-a.y)/(Math.hypot(b0.x-a0.x,b0.y-a0.y)||1));
      const m0=toVB((a0.x+b0.x)/2,(a0.y+b0.y)/2),m1=toVB((a.x+b.x)/2,(a.y+b.y)/2);
      const wx=(m0.x-base.v.x)/base.v.k,wy=(m0.y-base.v.y)/base.v.k;
      v.k=k;v.x=m1.x-wx*k;v.y=m1.y-wy*k;gxApply();
    }
  });
  const up=e=>{pts.delete(e.pointerId);snap();};
  svg.addEventListener("pointerup",up);
  svg.addEventListener("pointercancel",up);
  svg.addEventListener("click",e=>{if(moved){e.preventDefault();e.stopPropagation();moved=false;}},true);
}
document.addEventListener("input",event=>{
  if(event.target.id==="gx-search"){gxState.q=event.target.value;gxSearch();}
});
document.addEventListener("keydown",event=>{
  if(event.target.id==="gx-search"&&event.key==="Enter"){const a=document.querySelector("#explorer .gnode.hit");if(a)location.hash=a.getAttribute("href");}
});
document.addEventListener("click",event=>{
  const g=event.target.closest("[data-gx]");
  if(g){
    const k=g.dataset.gx;
    if(k==="crit"){gxState.crit=!gxState.crit;render();}
    else if(k==="fit"){gxFit();gxApply();}
    else gxZoom(k==="in"?1.25:.8);
  }
  const r=event.target.closest("[data-range]");
  if(r){metricsRange.span=r.dataset.range;render();}
});

// ---------------------------------------------------------------- Metrics
// metricsRange filters every chart of the Metrics page.
const metricsRange={span:"all"};
const mxSpans=[["5m","5 m",300e3],["15m","15 m",900e3],["1h","1 h",3600e3],["all","All",Infinity]];
// mxWindow cuts the samples and attempts to the selected range. The state at
// the start of the range is carried in, and the last sample out to now.
function mxWindow(m){
  const now=mxAt(m.now)||Date.now(),span=(mxSpans.find(s=>s[0]===metricsRange.span)||mxSpans[3])[2];
  const atts=insight.data.attempts?.attempts||[],S=m.samples||[];
  let t0=now-span;
  if(span===Infinity){
    t0=now-60e3;
    for(const s of S){const t=mxAt(s.at);if(t<t0)t0=t;}
    for(const a of atts){const t=mxAt(a.started_at);if(t<t0)t0=t;}
  }
  const before=S.filter(s=>mxAt(s.at)<t0).pop(),inside=S.filter(s=>mxAt(s.at)>=t0);
  const samples=[...(before?[{...before,at:new Date(t0).toISOString()}]:[]),...inside];
  if(samples.length&&mxAt(samples[samples.length-1].at)<now)samples.push({...samples[samples.length-1],at:new Date(now).toISOString()});
  const attempts=atts.filter(a=>(a.ended_at?mxAt(a.ended_at):now)>=t0);
  return {now,t0,samples,attempts};
}
const mxWorkers=A=>[...new Set(A.map(a=>a.worker||"none"))].sort((a,b)=>a.localeCompare(b,undefined,{numeric:true}));
function mxTip(a,now){
  const s=mxAt(a.started_at),e=a.ended_at?mxAt(a.ended_at):now;
  return `${a.mission} / ${a.action} · attempt ${a.n} on ${a.worker||"no worker"}\n${a.outcome.replace("_"," ")}, ${chartDur(a.duration_seconds)} (${chartClock(s)} to ${a.ended_at?chartClock(e):"now"})${a.retried?"\nretried after this attempt":""}${a.error?"\n"+a.error:""}`;
}
// mxGantt: one lane per worker, one bar per attempt, coloured by outcome.
function mxGantt(A,t0,now){
  if(!A.length)return chartEmpty("No attempt overlaps this time range: no worker ran a todo in it.");
  const lanes=mxWorkers(A),t1=now+(now-t0)*.02,W=960,L=64,R=14,T=6,LH=24,h=lanes.length*LH,H=T+h+34,w=W-L-R;
  const x=t=>L+(Math.min(t1,Math.max(t0,t))-t0)/(t1-t0)*w;
  let s="";
  lanes.forEach((ln,i)=>{
    const y=T+i*LH;
    s+=`<rect class="lane${i%2?" odd":""}" x="${L}" y="${y}" width="${w}" height="${LH}"/>`+(ln==="none"?`<text x="${L-8}" y="${y+16}" text-anchor="end">none</text>`:`<a href="${esc(hash("worker",ln))}"><title>Open worker ${esc(ln)}</title><text class="lane-label" x="${L-8}" y="${y+16}" text-anchor="end">${esc(ln)}</text></a>`);
  });
  for(const a of A){
    const s0=mxAt(a.started_at),e=a.ended_at?mxAt(a.ended_at):now;
    if(!Number.isFinite(s0))continue;
    const x1=x(s0),x2=Math.max(x1+2,x(e)),y=T+lanes.indexOf(a.worker||"none")*LH+4;
    s+=`<a href="${esc(hash("todo",a.mission,a.action))}"><rect class="bar ${esc(a.outcome)}" x="${x1.toFixed(1)}" y="${y}" width="${(x2-x1).toFixed(1)}" height="${LH-8}" rx="2" fill="${outcomeColors[a.outcome]||chartColors.open}"><title>${esc(mxTip(a,now))}</title></rect></a>`;
  }
  const xn=x(now).toFixed(1);
  s+=chartTimeAxis(t0,t1,L,W-R,T+h)+`<line class="now-line" x1="${xn}" x2="${xn}" y1="${T-2}" y2="${T+h}"/><text class="now-label" x="${xn}" y="${T+h+30}" text-anchor="middle">now</text>`;
  return `<figure class="chart mx-gantt"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Attempts per worker over time">${s}</svg>${chartLegend(Object.entries(outcomeColors).map(([k,c])=>[k.replace("_"," "),c,A.filter(a=>a.outcome===k).length]))}</figure>`;
}
// mxHeatmap: busy seconds per worker and UTC hour of day.
function mxHeatmap(A,t0,now){
  const list=A.filter(a=>Number.isFinite(mxAt(a.started_at)));
  if(!list.length)return chartEmpty("No attempt in this range, so no worker has busy time to show.");
  const lanes=mxWorkers(list),cells=lanes.map(()=>Array.from({length:24},()=>({s:0,n:0})));
  for(const a of list){
    const row=cells[lanes.indexOf(a.worker||"none")],st=mxAt(a.started_at),end=Math.min(now,a.ended_at?mxAt(a.ended_at):now);
    if(st>=t0)row[new Date(st).getUTCHours()].n++;
    let c=Math.max(t0,st),guard=0;
    while(c<end&&guard++<800){const nx=Math.min(end,(Math.floor(c/3600e3)+1)*3600e3);row[new Date(c).getUTCHours()].s+=(nx-c)/1000;c=nx;}
  }
  const max=Math.max(1e-9,...cells.flat().map(c=>c.s)),W=640,L=44,R=8,T=4,CH=22,cw=(W-L-R)/24,H=T+lanes.length*CH+20;
  let s="";
  lanes.forEach((ln,i)=>{
    const y=T+i*CH;
    s+=`<text x="${L-6}" y="${y+15}" text-anchor="end">${esc(ln)}</text>`;
    cells[i].forEach((c,hr)=>{s+=`<rect class="cell${c.s?"":" cell0"}" x="${(L+hr*cw+1).toFixed(1)}" y="${y+1}" width="${(cw-2).toFixed(1)}" height="${CH-2}" rx="2"${c.s?` fill="${chartColors.running}" fill-opacity="${(.12+.88*c.s/max).toFixed(2)}"`:""}><title>${esc(`${ln}, ${String(hr).padStart(2,"0")}:00 to ${String(hr+1).padStart(2,"0")}:00 UTC: ${chartDur(c.s)} busy, ${count(c.n,"attempt")} started`)}</title></rect>`;});
  });
  for(let hr=0;hr<24;hr+=3)s+=`<text x="${(L+hr*cw+cw/2).toFixed(1)}" y="${H-4}" text-anchor="middle">${String(hr).padStart(2,"0")}h</text>`;
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Worker activity by hour of day">${s}</svg><figcaption class="legend"><span>Darker = busier; the busiest cell holds <b>${esc(chartDur(max))}</b> of attempt time.</span></figcaption></figure>`;
}
// mxHistogram: durations of finished attempts in 12 bins, p50 and p90 marked.
function mxHistogram(A){
  const d=A.filter(a=>a.outcome!=="running"&&Number.isFinite(a.duration_seconds)).map(a=>a.duration_seconds).sort((x,y)=>x-y);
  if(!d.length)return chartEmpty("No finished attempt in this range, so there is no duration to bin yet.");
  const top=Math.max(d[d.length-1],.001),N=12,bw=top/N,counts=Array(N).fill(0);
  d.forEach(v=>counts[Math.min(N-1,Math.floor(v/bw))]++);
  const W=640,H=200,L=42,R=12,T=20,B=26,w=W-L-R,h=H-T-B,cmax=niceMax(Math.max(...counts));
  let s="";
  for(const f of [0,.5,1]){const yy=T+h-f*h;s+=`<line class="grid" x1="${L}" x2="${W-R}" y1="${yy}" y2="${yy}"/><text x="${L-6}" y="${yy+4}" text-anchor="end">${Math.round(cmax*f)}</text>`;}
  counts.forEach((c,i)=>{if(!c)return;const bh=c/cmax*h;s+=`<rect x="${(L+i*w/N+1).toFixed(1)}" y="${(T+h-bh).toFixed(1)}" width="${(w/N-2).toFixed(1)}" height="${bh.toFixed(1)}" rx="2" fill="${chartColors.succeeded}"><title>${esc(`${chartDur(i*bw)} to ${chartDur((i+1)*bw)}: ${count(c,"attempt")}`)}</title></rect>`;});
  const p50=chartQuantile(d,.5),p90=chartQuantile(d,.9);
  for(const [name,val,side] of [["p50",p50,"end"],["p90",p90,"start"]]){
    const xx=L+val/top*w,anchor=side==="start"&&xx>W-90?"end":side==="end"&&xx<L+70?"start":side;
    s+=`<line class="marker" x1="${xx.toFixed(1)}" x2="${xx.toFixed(1)}" y1="${T-4}" y2="${T+h}"><title>${name}: ${esc(chartDur(val))}</title></line><text class="marker-label" x="${(xx+(anchor==="start"?4:-4)).toFixed(1)}" y="${T-8}" text-anchor="${anchor}">${name} ${esc(chartDur(val))}</text>`;
  }
  s+=`<line class="axis" x1="${L}" x2="${W-R}" y1="${T+h}" y2="${T+h}"/><text x="${L}" y="${H-6}">0 s</text><text x="${L+w/2}" y="${H-6}" text-anchor="middle">${esc(chartDur(top/2))}</text><text x="${W-R}" y="${H-6}" text-anchor="end">${esc(chartDur(top))}</text>`;
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Attempt duration histogram">${s}</svg><figcaption class="legend"><span>${count(d.length,"finished attempt")}</span><span>p50 <b>${esc(chartDur(p50))}</b></span><span>p90 <b>${esc(chartDur(p90))}</b></span><span>max <b>${esc(chartDur(top))}</b></span></figcaption></figure>`;
}
// mxFailures: failed, timed out and retried attempts per time bucket.
function mxFailures(A,t0,now){
  const span=now-t0,size=[60e3,300e3,900e3,3600e3,21600e3].find(b=>span/b<=60)||86400e3;
  const start=Math.floor(t0/size)*size,n=Math.max(1,Math.ceil((now-start)/size));
  const times=Array.from({length:n},(_,i)=>start+i*size),f=Array(n).fill(0),to=Array(n).fill(0),re=Array(n).fill(0);
  for(const a of A){
    if(!a.ended_at)continue;
    const e=mxAt(a.ended_at);if(!(e>=t0))continue;
    const i=Math.min(n-1,Math.max(0,Math.floor((e-start)/size)));
    if(a.outcome==="failed")f[i]++;
    if(a.outcome==="timed_out")to[i]++;
    if(a.retried)re[i]++;
  }
  if(![...f,...to,...re].some(Boolean))return chartEmpty(A.length?`No failure, timeout or retry among the ${count(A.length,"attempt")} in this range.`:"No attempt in this range, so nothing failed or was retried.");
  return timeChart({times,bars:true,series:[{name:"failed",color:outcomeColors.failed,values:f},{name:"timed out",color:outcomeColors.timed_out,values:to},{name:"retried",color:chartColors.retried,values:re}],label:"Failures, timeouts and retries"})+`<p class="muted mx-note">One group of bars per ${size/60e3} min, by the end time of each attempt; legend values are the last bucket.</p>`;
}
// mxBurndown replays the journal per mission: remaining = todos not succeeded.
function mxBurndown(t0,now){
  if(mxJournal.error&&!mxJournal.entries.length)return chartEmpty(`The journal did not answer (${mxJournal.error}), so the burndown cannot be replayed.`);
  const per=new Map();
  for(const e of mxJournal.entries){
    const t=mxAt(e.at);
    if(!e.mission||!Number.isFinite(t))continue;
    let st=per.get(e.mission);
    if(!st)per.set(e.mission,st={status:new Map(),rem:0,points:[]});
    const set=(id,to)=>{const was=st.status.get(id);if(was===to)return;st.rem+=(to!=="succeeded"?1:0)-(was!==undefined&&was!=="succeeded"?1:0);st.status.set(id,to);};
    for(const id of e.actions||[])if(!st.status.has(id))set(id,"pending");
    if(e.action&&!st.status.has(e.action))set(e.action,"pending");
    if(e.kind==="action.status"&&e.action&&e.to)set(e.action,e.to);
    const last=st.points[st.points.length-1];
    if(!last||last[1]!==st.rem)st.points.push([t,st.rem]);
  }
  const order=[...model.missions.keys(),...per.keys()].filter((id,i,a)=>a.indexOf(id)===i&&per.has(id));
  const shown=order.slice(0,chartSeries.length);
  const series=shown.map((id,i)=>{
    const p=per.get(id).points,before=p.filter(q=>q[0]<t0).pop(),pts=[...(before?[[t0,before[1]]]:[]),...p.filter(q=>q[0]>=t0)];
    if(pts.length)pts.push([now,pts[pts.length-1][1]]);
    return {name:id,color:chartSeries[i],points:pts};
  });
  const more=order.length>shown.length?`<p class="muted mx-note">${order.length-shown.length} more missions are not drawn.</p>`:"";
  return chartLines({series,t0,t1:now,step:true,label:"Burndown per mission",empty:"No mission has a todo in the journal for this range, so nothing burns down yet."})+more;
}
function metricsView(){
  const m=insight.data.metrics;
  const head=hero("Metrics","Missions and todos by state, throughput, latency, retries and worker use, from the journal and the attempts.")+"<!--error-->";
  if(!m)return head+loading("the series");
  const {now,t0,samples:S,attempts:A}=mxWindow(m),times=S.map(s=>mxAt(s.at));
  const by=(field,keys)=>keys.map(k=>({name:k,color:chartColors[k],values:S.map(s=>(s[field]||{})[k]||0)}));
  const delta=S.map((s,i)=>i?Math.max(0,s.done-S[i-1].done):0);
  const tiles=[[m.latency.p50.toFixed(1)+" s","Todo latency p50"],[m.latency.p90.toFixed(1)+" s","Todo latency p90"],[m.done_last_minute,"Done in the last minute"],[Math.round(m.utilisation*100)+" %","Worker utilisation"],[m.totals.retries,"Retries"],[m.totals.failed,"Failures"]];
  const range=`<div class="mx-range"><span class="field-label">Time range</span><span class="toggle" role="group" aria-label="Time range">${mxSpans.map(([k,l])=>`<button type="button" data-range="${k}" aria-pressed="${metricsRange.span===k}">${l}</button>`).join("")}</span><span class="muted">${chartClock(t0)} to ${chartClock(now)} UTC · ${count(A.length,"attempt")} · ${count(S.length,"sample")}</span></div>`;
  const attErr=insight.data.attemptsError,noAtt=attErr&&!insight.data.attempts?chartEmpty(`The attempts route did not answer (${attErr}), so this chart has no data.`):"";
  const chart=(title,ic,body,cls="")=>`<section class="panel${cls?" "+cls:""}">${panelHead(ic,title)}<div class="chart-wrap">${body}</div></section>`;
  const noSample="No sample in this range: samples are taken when the journal changes.";
  return head+range+`<div class="stats six">${tiles.map(([v,l])=>`<div class="stat plain"><div><strong>${esc(v)}</strong><span>${esc(l)}</span></div></div>`).join("")}</div><div class="mx-grid">`+
    chart("Workers: attempts over time","sessions",noAtt||mxGantt(A,t0,now),"wide")+
    chart("Cumulative flow: todos by state","tree",chartStackArea({times,series:["succeeded","failed","blocked","running","starting","pending"].map(k=>({name:k,color:chartColors[k],values:S.map(s=>(s.todos||{})[k]||0)})),label:"Cumulative flow of todos by state",empty:noSample}))+
    chart("Queue depth","list",S.length?timeChart({times,series:[{name:"pending",color:chartColors.pending,values:S.map(s=>(s.todos||{}).pending||0)},{name:"active",color:chartColors.active,values:S.map(s=>s.active||0)}],label:"Queue depth"}):chartEmpty(noSample))+
    chart("Burndown per mission","roadmap",mxBurndown(t0,now))+
    chart("Attempt duration","clock",noAtt||mxHistogram(A))+
    chart("Failures, timeouts and retries","drop",noAtt||mxFailures(A,t0,now))+
    chart("Worker activity by hour of day (UTC)","metrics",noAtt||mxHeatmap(A,t0,now))+
    chart("Todos by state","tree",timeChart({times,series:by("todos",["pending","running","succeeded","failed","blocked"]),label:"Todos by state"}))+
    chart("Missions by state","mission",timeChart({times,series:by("missions",["pending","running","succeeded","failed"]),label:"Missions by state"}))+
    chart("Throughput: todos done per sample","pulse",timeChart({times,bars:true,series:[{name:"done",color:chartColors.done,values:delta}],label:"Throughput"}))+
    chart("Retries and failures (cumulative)","drop",timeChart({times,series:[{name:"retries",color:chartColors.retries,values:S.map(s=>s.retries)},{name:"failures",color:chartColors.failed,values:S.map(s=>s.failed)}],label:"Retries and failures"}))+
    chart("Worker utilisation","sessions",timeChart({times,max:1,format:v=>Math.round(v*100)+" %",series:[{name:`active of ${m.workers}`,color:chartColors.utilisation,values:S.map(s=>m.workers?Math.min(1,s.active/m.workers):0)}],label:"Worker utilisation"}))+
    `<section class="panel">${panelHead("clock","Todo latency")}<p class="latency">${m.latency.count} finished todos · p50 <b>${m.latency.p50.toFixed(1)} s</b> · p90 <b>${m.latency.p90.toFixed(1)} s</b> · max <b>${m.latency.max.toFixed(1)} s</b></p></section></div>`;
}

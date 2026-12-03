// ---------------------------------------------------------------- Projects
// Projects (tenants), the project graph and its growth:
//   header      a project switcher; the project is in the URL, /p/<id>/
//   #/notes     notes as post-its, and goals with their dependencies and
//               scores charted per version
//   #/replay/<index>   the graph replayed event by event: play, pause,
//               speed, scrub; done work on the left, targets on the right;
//               a vertical list of the events, each linked to its step
//   #/versions/<build>   attempts compared across builds, engines and
//               models; a build filters the attempts and journal entries
insightSections.push("goals","notes","replay","versions");
Object.assign(sectionTitle,{goals:"Goals",notes:"Notes and goals",replay:"Graph replay",versions:"Versions"});
sectionViews.notes=()=>notesView();
sectionViews.goals=()=>notesView(true);
sectionViews.replay=p=>projectReplayView(p);
sectionViews.versions=p=>versionsView(p);
let projectGraph;
async function readProjectGraph(){
  projectGraph=await getJSON("/console/v1/graph");
}
async function loadGraph(parts){
  await readProjectGraph();
  insight.data[parts[0]]=projectGraph.rev;
}
sectionLoaders.goals=sectionLoaders.notes=loadGraph;
sectionLoaders.replay=loadGraph;
sectionLoaders.versions=async parts=>{
  const build=parts[1]||"";
  const [m,att,hist]=await Promise.all([getJSON("/console/v1/metrics"),
    build?getJSON("/console/v1/attempts?"+new URLSearchParams({build,limit:"300"})):null,
    build?getJSON("/console/v1/history?"+new URLSearchParams({build,limit:"300"})):null]);
  insight.data.versions={build,versions:m.versions||[],current:m.build||"",att,hist};
};

// versionLine is the version stamp of an attempt, for its detail.
function versionLine(a){
  const parts=[["build",a.build],["driver",a.driver],["engine",a.engine],["engine version",a.engine_version],["model",a.model]].filter(p=>p[1]);
  if(!parts.length)return "";
  return `<p class="ver-line">${parts.map(([k,v])=>k==="build"?`<a href="${esc(hash("versions",v))}">${esc(k)} <code>${esc(v)}</code></a>`:`<span>${esc(k)} <code>${esc(v)}</code></span>`).join(" ")}</p>`;
}

// ---------------------------------------------------------------- switcher
async function projectSwitcher(){
  const sel=document.getElementById("project-select");
  const list=await getJSON("/console/v1/projects").catch(()=>[]);
  if(!Array.isArray(list)||!list.length)return;
  if(!PROJECT){
    location.replace("/p/demo/"+location.search+location.hash);
    return;
  }
  const options=list.map(p=>`<option value="${esc(p.id)}">${esc(p.title)}</option>`).join("");
  if(sel.innerHTML!==options)sel.innerHTML=options;
  sel.value=decodeURIComponent(PROJECT);
  sel.disabled=false;
  sel.onchange=()=>{location.href="/p/"+encodeURIComponent(sel.value)+"/"+hash(readRoute()[0])};
}

// ---------------------------------------------------------------- notes and goals
const nodeChip=s=>`<span class="chip ${esc({todo:"open",active:"active",done:"done",failed:"failed"}[s]||"open")}">${esc(s||"todo")}</span>`;
const verColors=["#3b82f6","#f59e0b","#10b981","#ef4444","#8b5cf6","#06b6d4","#ec4899","#84cc16"];
function scoreChart(scores){
  if(!scores||!scores.length)return `<p class="muted">No score recorded yet.</p>`;
  const vers=[...new Set(scores.map(s=>s.version))],color=v=>verColors[vers.indexOf(v)%verColors.length];
  const P=28,H=150,slot=96,W=Math.max(360,2*P+slot*vers.length);
  const ys=scores.map(s=>s.value),y0=Math.min(0,...ys),y1=Math.max(0,...ys);
  const step=(W-2*P)/vers.length;
  const X=v=>P+(vers.indexOf(v)+.5)*step;
  const Y=v=>H-P-(v-y0)/(y1-y0||1)*(H-2*P);
  const latest=new Map(scores.map(s=>[s.version,s.value]));
  const line=vers.map((v,i)=>`${i?"L":"M"}${X(v)} ${Y(latest.get(v))}`).join("");
  const labels=vers.map(v=>`<g><title>${esc(v)}</title><text class="s" text-anchor="middle" x="${X(v)}" y="${H-8}">${esc(fitLabel(v,step-12,"11px Inter, Arial, sans-serif",{keepTail:true}))}</text></g>`).join("");
  const dots=scores.map(s=>`<circle cx="${X(s.version)}" cy="${Y(s.value)}" r="4" fill="${color(s.version)}"><title>${esc(`${s.value}${s.metric?" "+s.metric:""} by ${s.version} at ${stamp(s.at)}`)}</title></circle>`).join("");
  const by=vers.map(v=>{const pts=scores.filter(s=>s.version===v),mean=pts.reduce((a,s)=>a+s.value,0)/pts.length;return `<tr><td><span class="ver-dot" style="background:${color(v)}"></span><a href="${esc(hash("versions",v))}"><code>${esc(v)}</code></a></td><td>${pts.length}</td><td>${mean.toFixed(3)}</td><td>${pts[pts.length-1].value}</td></tr>`}).join("");
  return `<div class="score-plot"><svg class="score-chart" style="min-width:${slot*vers.length}px" viewBox="-8 -8 ${W+16} ${H+16}" role="img" aria-label="Goal scores by version"><line class="axis" x1="${P}" y1="${H-P}" x2="${W-P}" y2="${H-P}"/><text class="s" x="${P}" y="${P-10}">${esc(String(y1))}</text>${labels}<path class="score-line" d="${line}"/>${dots}</svg></div><table class="data"><thead><tr><th>Version</th><th>Scores</th><th>Mean</th><th>Latest</th></tr></thead><tbody>${by}</tbody></table>`;
}
function notesView(goalsOnly=false){
  const g=projectGraph,head=goalsOnly?hero("Goals","")+"<!--error-->":hero("Notes and goals","Notes are steps no driver runs: manual work, facts done outside, post-its. Goals derive their state from what they depend on; a goal's score is charted per version.",`<a class="text-link" href="${esc(hash("replay"))}">Replay the graph</a>`)+"<!--error-->";
  if(!g)return head+loading("the project graph");
  const deps={};for(const e of g.edges)if(!e.removed_rev)(deps[e.from]||=[]).push(e.to);
  const byId=Object.fromEntries(g.nodes.map(n=>[n.id,n]));
  const notes=g.nodes.filter(n=>n.kind==="note"),goals=g.nodes.filter(n=>n.kind==="goal");
  const link=id=>`<a href="${esc(hash("replay",String(g.events.findIndex(e=>e.node===id)+1)))}">${esc(byId[id]?.title||id)}</a>`;
  const postits=notes.length?notes.map(n=>`<article class="postit ${esc(n.state)} kb-row" id="note-${esc(n.id)}"><header>${nodeChip(n.state)}<code>${esc(n.id)}</code></header><h3>${esc(n.title)}</h3>${n.body?`<p class="postit-body">${esc(n.body)}</p>`:""}<footer>${n.author?`<span>by ${esc(n.author)}</span>`:""}${n.done_at?`<span>done <time title="${esc(n.done_at)}">${esc(stamp(n.done_at))}</time></span>`:`<span>added <time title="${esc(n.added_at)}">${esc(stamp(n.added_at))}</time></span>`}${(deps[n.id]||[]).length?`<span>after ${deps[n.id].map(link).join(", ")}</span>`:""}${(n.links||[]).map(l=>/^https?:\/\//.test(l)?`<a href="${esc(l)}" rel="noreferrer">${esc(l)}</a>`:`<code>${esc(l)}</code>`).join(" ")}</footer></article>`).join(""):empty("No note yet. Add one with swarmctl note.");
  const goalRows=goals.length?goals.map(n=>`<section class="panel goal-panel kb-row" id="goal-${esc(n.id)}"><div class="panel-head"><h2>${icon("flag",16)}${esc(n.title)}</h2>${nodeChip(n.state)}</div>${n.body?`<p>${esc(n.body)}</p>`:""}<p class="muted">Depends on ${(deps[n.id]||[]).map(d=>`${link(d)} ${nodeChip(byId[d]?.state)}`).join(", ")||"nothing yet"}</p>${n.scores?.length?scoreChart(n.scores):""}</section>`).join(""):empty("No goal yet. Add one with swarmctl goal.");
  if(goalsOnly)return head+goalRows;
  return head+`<section class="panel"><div class="panel-head"><h2>${icon("mem",16)}Notes</h2><span class="muted">${notes.filter(n=>n.state==="done").length} of ${notes.length} done</span></div><div class="postits">${postits}</div></section><h2 class="section-title">Goals</h2>${goalRows}`;
}

// ---------------------------------------------------------------- timeline
const replayKeys=[["← / k","Previous step"],["→ / j","Next step"],["Space","Play or pause"],["Home / End","First or last step"],["+ / −","Change speed"],["f","Fit graph"],["?","Keyboard shortcuts"]];
const tl={idx:0,playing:false,speed:1,timer:0,fit:true};
function tlLayout(g){
  const deps=new Map(g.nodes.map(n=>[n.id,[]]));
  for(const e of g.edges)if(!e.removed_rev)deps.get(e.from)?.push(e.to);
  const columns=new Map(),rows=new Map();
  function depth(id){
    if(columns.has(id))return columns.get(id);
    columns.set(id,0);
    const parents=deps.get(id)||[];
    const col=parents.length?1+Math.max(...parents.map(depth)):0;
    columns.set(id,col);
    return col;
  }
  // Independent missions share a grid below the dependency chains.
  const linked=new Set(g.edges.flatMap(e=>[e.from,e.to]));
  const placed=new Map();
  for(const n of g.nodes.filter(n=>linked.has(n.id))){
    const col=depth(n.id),row=rows.get(col)||0;
    rows.set(col,row+1);
    placed.set(n.id,{x:20+col*222,y:20+row*71});
  }
  const firstFreeRow=Math.max(0,...rows.values());
  const separate=g.nodes.filter(n=>!linked.has(n.id));
  const across=Math.min(5,Math.ceil(Math.sqrt(separate.length)));
  separate.forEach((n,i)=>placed.set(n.id,{x:20+i%across*222,y:20+(firstFreeRow+Math.floor(i/across))*71}));
  return placed;
}
function replayLabel(e,nodes){
  const title=e.title||nodes.get(e.node)?.title||e.node;
  switch(e.kind){
    case "node.added":return "added "+title;
    case "node.updated":return "edited "+title;
    case "node.state":return title+" is "+e.state;
    case "edge.added":return title+" depends on "+(nodes.get(e.target)?.title||e.target);
    case "edge.removed":return title+" no longer depends on "+(nodes.get(e.target)?.title||e.target);
    case "goal.score":return title+" scored "+e.value+(e.version?" · "+e.version:"");
    default:return e.kind;
  }
}
function replayGraph(g){
  const pos=tlLayout(g),points=[...pos.values()];
  const w=Math.max(0,...points.map(p=>p.x))+212,h=Math.max(0,...points.map(p=>p.y))+74;
  const edges=g.edges.map((e,i)=>{
    const a=pos.get(e.to),b=pos.get(e.from);
    if(!a||!b)return "";
    const x=a.x+190,y=a.y+26,z=b.x,t=b.y+26,m=(x+z)/2;
    return `<path class="wire" data-edge="${i}" d="M${x} ${y}C${m} ${y} ${m} ${t} ${z} ${t}" marker-end="url(#tl-arrow)"/>`;
  }).join("");
  const nodes=g.nodes.map((n,i)=>{
    const {x,y}=pos.get(n.id);
    return `<g transform="translate(${x} ${y})"><g class="replay-node" role="button" tabindex="0" data-tl-node="${i}"><title></title><rect class="node-box" width="190" height="52" rx="8"/><circle class="node-dot" cx="13" cy="15" r="3"/><text class="node-meta" x="23" y="18"></text><text class="node-title" x="11" y="38"></text></g></g>`;
  }).join("");
  return `<div id="tl-canvas" class="tl-canvas" data-keep-scroll><svg class="tl-graph" style="--graph-width:${w}px;--graph-height:${h}px" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" aria-label="Project graph"><defs><marker id="tl-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0L10 5L0 10z"/></marker></defs>${edges}${nodes}</svg></div>`;
}
function projectReplayView(){
  const g=projectGraph,events=g?.events||[];
  const head=`<div class="page-title"><div><div class="overline">${icon("history",13)}Project history</div><h1>Graph replay</h1></div><button class="soft-btn" data-tl="help">Shortcuts <kbd>?</kbd></button></div><!--error-->`;
  if(!g)return head+loading("the project graph");
  if(!events.length)return head+empty("No graph events have been recorded.");
  const nodes=new Map(g.nodes.map(n=>[n.id,n]));
  const list=events.map((e,i)=>`<li><button id="tl-step-${i+1}" data-tl-idx="${i+1}"><i data-tick="${esc(e.kind)}"></i><time>${esc(stamp(e.at))}</time><span>${esc(replayLabel(e,nodes))}</span></button></li>`).join("");
  const ticks=events.map((e,i)=>`<i title="${esc(e.kind)} · Step ${i+1}" data-tick="${esc(e.kind)}" style="left:${100*(i+1)/events.length}%"></i>`).join("");
  return head+`<section class="work-card replay-deck" data-graph-rev="${events.at(-1).rev}"><div class="replay-bar">
    <button class="soft-btn" data-tl="back" aria-label="Previous step">←</button><button class="soft-btn" data-tl="play"></button><button class="soft-btn" data-tl="next" aria-label="Next step">→</button>
    <button class="soft-btn" data-tl="speed" title="Change playback speed"></button><output id="tl-position"></output>
    <span class="replay-hint">← → Step · Space Play</span><button class="soft-btn" data-tl="natural" title="Actual size">1:1</button><button class="soft-btn" data-tl="fit">Fit graph</button></div>
    ${replayGraph(g)}<div class="replay-track"><div class="event-ticks" aria-hidden="true">${ticks}</div><input id="tl-scrub" type="range" min="0" max="${events.length}" aria-label="Replay step"></div></section>
    <div class="replay-detail"><section id="tl-event" class="work-card" aria-label="Current event"></section><section class="work-card">${workHeading("list","Event journal",quantity(events.length))}<ol id="tl-journal" data-keep-scroll class="tl-list">${list}</ol></section></div>`;
}
function tlRole(e,node){
  const cause=e.caused_by?.node||"";
  if(cause==="operator")return "Operator";
  if(cause.startsWith("attempt/"))return "Worker";
  if(cause.startsWith("todo/")||cause.startsWith("goal/"))return "Scheduler";
  if(e.driver||e.engine)return "Driver";
  if(e.kind==="node.state"&&["goal","mission"].includes(node?.kind))return "Scheduler";
  return "Role unrecorded";
}
function syncReplay(reveal=false){
  const deck=document.querySelector(".replay-deck");
  if(!deck)return;
  const g=projectGraph,events=g.events,part=readRoute()[1];
  tl.idx=Math.min(events.length,Math.max(0,part===undefined?events.length:Math.trunc(Number(part)||0)));
  const e=events[tl.idx-1],rev=e?.rev||0,changed=deck.dataset.step!==String(tl.idx);
  deck.dataset.step=tl.idx;
  deck.dataset.fit=tl.fit;
  deck.querySelector("[data-tl=play]").innerHTML=icon(tl.playing?"pause":"play",13)+(tl.playing?"Pause":"Play");
  deck.querySelector("[data-tl=speed]").textContent=tl.speed+"×";
  deck.querySelector("#tl-position").textContent=`Step ${tl.idx} / ${events.length} · Rev ${rev}`;
  deck.querySelector("#tl-scrub").value=tl.idx;
  if(!changed)return;
  const nodes=new Map(g.nodes.map(n=>[n.id,n])),titles=new Map();
  for(const event of events){
    if(event.rev>rev)break;
    if(event.title)titles.set(event.node,event.title);
  }
  for(const el of deck.querySelectorAll("[data-tl-node]")){
    const n=g.nodes[Number(el.dataset.tlNode)],visible=n.added_rev<=rev;
    el.classList.toggle("visible",visible);
    el.setAttribute("aria-hidden",String(!visible));
    el.setAttribute("tabindex",visible?"0":"-1");
    if(!visible)continue;
    const state=(n.states||[]).filter(s=>s.rev<=rev).at(-1)?.state||"todo";
    el.dataset.state=state;
    const title=titles.get(n.id)||n.title;
    const score=n.scores?.filter(s=>s.rev<=rev).at(-1);
    el.querySelector("title").textContent=title+" · "+state;
    el.querySelector(".node-title").textContent=fitLabel(title,166,"600 12px Inter, sans-serif");
    el.querySelector(".node-meta").textContent=n.kind+" · "+state+(score?" · "+score.value:"");
    el.classList.toggle("current",e?.node===n.id);
    if(e?.node===n.id&&!matchMedia("(prefers-reduced-motion: reduce)").matches){
      el.querySelector(".node-box").animate([{strokeWidth:1.5},{strokeWidth:3.5},{strokeWidth:1.5}],{duration:480});
    }
  }
  for(const path of deck.querySelectorAll("[data-edge]")){
    const edge=g.edges[Number(path.dataset.edge)];
    path.style.opacity=edge.added_rev<=rev&&(!edge.removed_rev||edge.removed_rev>rev)?"1":"0";
  }
  const card=document.getElementById("tl-event");
  if(e){
    const why=e.why||(e.caused_by?"Triggered by "+e.caused_by.node+" at revision "+e.caused_by.event+".":"No reason recorded.");
    card.innerHTML=`<div class="overline"><i data-tick="${esc(e.kind)}"></i>${esc(e.kind)}</div><h2>${esc(replayLabel(e,nodes))}</h2><p>${esc(why)}</p><footer><span>${esc(tlRole(e,nodes.get(e.node)))}</span><time>${esc(stamp(e.at))} UTC</time></footer>`;
  }else card.innerHTML='<div class="overline">Revision 0</div><h2>Before the first event</h2>';
  const list=document.getElementById("tl-journal");
  list.querySelector("[aria-current]")?.removeAttribute("aria-current");
  const current=list.children[tl.idx-1]?.firstElementChild;
  current?.setAttribute("aria-current","step");
  if(reveal&&current){
    const rect=current.getBoundingClientRect(),box=list.getBoundingClientRect();
    if(rect.top<box.top||rect.bottom>box.bottom){
      // Older engines ignore the container option. Scroll the journal directly there.
      let scoped=false;
      const options={block:"nearest",get container(){scoped=true;return "nearest"}};
      if(tl.scopedScroll===undefined){
        document.createElement("div").scrollIntoView(options);
        tl.scopedScroll=scoped;
      }
      if(tl.scopedScroll)current.scrollIntoView(options);
      else list.scrollTop+=rect.top<box.top?rect.top-box.top:rect.bottom-box.bottom;
    }
  }
}
function tlGo(i){
  const n=projectGraph?.events.length||0;
  i=Math.max(0,Math.min(n,i));
  if(i===n)tlStop();
  history.replaceState(history.state,"",hash("replay",String(i)));
  document.getElementById("main").dataset.route=location.hash;
  syncReplay(true);
}
function tlStop(){tl.playing=false;clearInterval(tl.timer)}
function tlTimer(){
  clearInterval(tl.timer);
  tl.timer=setInterval(()=>tlGo(tl.idx+1),1000/tl.speed);
}
function replayCommand(cmd){
  const n=projectGraph?.events.length||0;
  if(cmd==="help"){toggleHelp();return}
  if(!n)return;
  switch(cmd){
    case "play":
      if(tl.playing)tlStop();
      else{if(tl.idx>=n)tlGo(0);tl.playing=true;tlTimer()}
      break;
    case "speed":case "faster":case "slower":{
      const speeds=[1,2,4],i=speeds.indexOf(tl.speed);
      tl.speed=speeds[cmd==="speed"?(i+1)%3:Math.max(0,Math.min(2,i+(cmd==="faster"?1:-1)))];
      if(tl.playing)tlTimer();
      break;
    }
    case "natural":tl.fit=false;break;
    case "fit":tl.fit=true;break;
    default:tlStop();tlGo(cmd==="start"?0:cmd==="end"?n:tl.idx+(cmd==="back"?-1:1));return;
  }
  syncReplay();
}
document.addEventListener("click",e=>{
  const ctrl=e.target.closest("[data-tl]");
  if(ctrl){replayCommand(ctrl.dataset.tl);return}
  const link=e.target.closest("[data-tl-idx]"),node=e.target.closest("[data-tl-node]");
  const track=e.target.closest(".event-ticks");
  if(track){
    const box=track.getBoundingClientRect();
    tlStop();tlGo(Math.round((e.clientX-box.left)/box.width*projectGraph.events.length));return;
  }
  if(!link&&!node)return;
  e.preventDefault();tlStop();
  if(link)tlGo(Number(link.dataset.tlIdx));
  else{
    const id=projectGraph.nodes[Number(node.dataset.tlNode)].id;
    const idx=projectGraph.events.slice(0,tl.idx).findLastIndex(e=>e.node===id);
    if(idx>=0)tlGo(idx+1);
  }
});
document.addEventListener("mousedown",e=>{
  if(e.button!==0||readRoute()[0]!=="replay")return;
  const control=e.target.closest("[data-tl],[data-tl-node],[data-tl-idx]");
  if(control){e.preventDefault();control.focus({preventScroll:true})}
});
document.addEventListener("input",e=>{if(e.target.id==="tl-scrub"){tlStop();tlGo(Number(e.target.value))}});

// ---------------------------------------------------------------- versions
function versionsView(parts){
  const d=insight.data.versions,head=hero("Versions","Every journal entry, run and attempt records the swarm build, driver, engine and model that produced it. Compare what each version cost and achieved; pick one to filter.")+"<!--error-->";
  if(!d)return head+loading("the versions");
  const pct=(a,b)=>b?Math.round(100*a/b)+"%":"n/a";
  const callsPerAttempt=v=>{
    // Older daemons only sent a total and used zero for missing telemetry.
    const reported=v.tool_call_attempts??(v.tool_calls>0?v.attempts:0);
    return reported?(v.tool_calls/reported).toFixed(1):"n/a";
  };
  const rows=d.versions.map(v=>`<tr class="kb-row${v.build===d.build?" kb-focus":""}"><td><a href="${esc(hash("versions",v.build))}"><code>${esc(v.build)}</code></a>${v.build===d.current?` <span class="chip active">running</span>`:""}</td><td>${esc(v.engine||"")} ${v.engine_version?`<code>${esc(v.engine_version)}</code>`:""}</td><td>${v.model?`<code>${esc(v.model)}</code>`:""}</td><td>${v.attempts}</td><td>${pct(v.succeeded,v.attempts)}</td><td>${v.retried}</td><td>${v.failed}</td><td>${v.mean_seconds}s</td><td>${v.p50_seconds}s</td><td>${callsPerAttempt(v)}</td></tr>`).join("");
  let body=`<section class="panel"><div class="panel-head"><h2>${icon("metrics",16)}By version</h2><span class="muted">this daemon: <code>${esc(d.current)}</code></span></div>${d.versions.length?`<div class="table-wrap"><table class="data"><thead><tr><th>Build</th><th>Engine</th><th>Model</th><th>Attempts</th><th>Succeeded</th><th>Retried</th><th>Failed</th><th>Mean</th><th>p50</th><th>Tool calls per attempt</th></tr></thead><tbody>${rows}</tbody></table></div>`:empty("No finished attempt yet.")}</section>`;
  if(d.build&&d.att)body+=`<section class="panel"><div class="panel-head"><h2>${icon("history",16)}Attempts of <code>${esc(d.build)}</code></h2><a class="text-link" href="${esc(hash("versions"))}">Clear the filter</a></div>${attemptTable(d.att.attempts||[])}</section>`;
  if(d.build&&d.hist)body+=`<section class="panel"><div class="panel-head"><h2>${icon("history",16)}Journal entries of <code>${esc(d.build)}</code></h2><span class="muted">${(d.hist.entries||[]).length} shown</span></div><ol class="tl-list">${(d.hist.entries||[]).slice(-200).reverse().map(e=>`<li><a href="${esc(hash("history",e.mission||"all",String(e.rev)))}"><time title="${esc(e.at)}">${esc(stamp(e.at))}</time><span>rev ${e.rev} ${esc(e.kind)} ${esc(e.mission||e.node||"")}${e.action?"/"+esc(e.action):""} ${esc(e.to||"")}</span></a></li>`).join("")}</ol></section>`;
  return head+body;
}

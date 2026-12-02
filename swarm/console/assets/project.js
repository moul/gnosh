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
insightSections.push("notes","replay","versions");
Object.assign(sectionTitle,{notes:"Notes and goals",replay:"Graph replay",versions:"Versions"});
sectionViews.notes=p=>notesView(p);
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
sectionLoaders.notes=loadGraph;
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
  sel.hidden=false;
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
function notesView(){
  const g=projectGraph,head=hero("Notes and goals","Notes are steps no driver runs: manual work, facts done outside, post-its. Goals derive their state from what they depend on; a goal's score is charted per version.",`<a class="text-link" href="${esc(hash("replay"))}">Replay the graph</a>`)+"<!--error-->";
  if(!g)return head+loading("the project graph");
  const deps={};for(const e of g.edges)if(!e.removed_rev)(deps[e.from]||=[]).push(e.to);
  const byId=Object.fromEntries(g.nodes.map(n=>[n.id,n]));
  const notes=g.nodes.filter(n=>n.kind==="note"),goals=g.nodes.filter(n=>n.kind==="goal");
  const link=id=>`<a href="${esc(hash("replay",String(g.events.findIndex(e=>e.node===id)+1)))}">${esc(byId[id]?.title||id)}</a>`;
  const postits=notes.length?notes.map(n=>`<article class="postit ${esc(n.state)} kb-row" id="note-${esc(n.id)}"><header>${nodeChip(n.state)}<code>${esc(n.id)}</code></header><h3>${esc(n.title)}</h3>${n.body?`<p class="postit-body">${esc(n.body)}</p>`:""}<footer>${n.author?`<span>by ${esc(n.author)}</span>`:""}${n.done_at?`<span>done <time title="${esc(n.done_at)}">${esc(stamp(n.done_at))}</time></span>`:`<span>added <time title="${esc(n.added_at)}">${esc(stamp(n.added_at))}</time></span>`}${(deps[n.id]||[]).length?`<span>after ${deps[n.id].map(link).join(", ")}</span>`:""}${(n.links||[]).map(l=>/^https?:\/\//.test(l)?`<a href="${esc(l)}" rel="noreferrer">${esc(l)}</a>`:`<code>${esc(l)}</code>`).join(" ")}</footer></article>`).join(""):empty("No note yet. Add one with swarmctl note.");
  const goalRows=goals.length?goals.map(n=>`<section class="panel goal-panel kb-row" id="goal-${esc(n.id)}"><div class="panel-head"><h2>${icon("flag",16)}${esc(n.title)}</h2>${nodeChip(n.state)}</div>${n.body?`<p>${esc(n.body)}</p>`:""}<p class="muted">Depends on ${(deps[n.id]||[]).map(d=>`${link(d)} ${nodeChip(byId[d]?.state)}`).join(", ")||"nothing yet"}</p>${n.scores?.length?scoreChart(n.scores):""}</section>`).join(""):empty("No goal yet. Add one with swarmctl goal.");
  return head+`<section class="panel"><div class="panel-head"><h2>${icon("mem",16)}Notes</h2><span class="muted">${notes.filter(n=>n.state==="done").length} of ${notes.length} done</span></div><div class="postits">${postits}</div></section><h2 class="section-title">Goals</h2>${goalRows}`;
}

// ---------------------------------------------------------------- timeline
const tl={idx:null,playing:false,speed:2,timer:0};
function tlLayout(g){
  const deps={};for(const e of g.edges)if(!e.removed_rev)(deps[e.from]||=[]).push(e.to);
  const col={},seen={};
  const depth=id=>{if(col[id]!==undefined)return col[id];if(seen[id])return 0;seen[id]=true;const d=(deps[id]||[]).map(depth);return col[id]=d.length?1+Math.max(...d):0};
  g.nodes.forEach(n=>depth(n.id));
  const rows={},pos={};
  for(const n of g.nodes.slice().sort((a,b)=>a.added_rev-b.added_rev)){const c=col[n.id];rows[c]=(rows[c]||0)+1;pos[n.id]={x:24+c*230,y:24+(rows[c]-1)*84}}
  return pos;
}
function tlStateAt(n,rev){let s="todo";for(const c of n.states||[])if(c.rev<=rev)s=c.state;return s}
function projectReplayView(parts){
  const g=projectGraph,head=hero("Graph replay","The project graph replayed as it grew: every node, edge, state change and score is a journal event. Done work sits on the left, targets on the right.")+"<!--error-->";
  if(!g)return head+loading("the project graph");
  const E=g.events,n=E.length;
  if(!n)return head+empty("The graph is empty: add a note, a goal or a mission.");
  if(parts[1]!==undefined&&!tl.playing)tl.idx=Math.max(0,Math.min(n,Number(parts[1])||0));
  if(tl.idx===null||tl.idx>n)tl.idx=n;
  const idx=tl.idx,rev=idx?E[idx-1].rev:0,prev=idx>1?E[idx-2].rev:0;
  const pos=tlLayout(g),NW=196,NH=58;
  const vis=g.nodes.filter(x=>x.added_rev<=rev);
  const edges=g.edges.filter(e=>e.added_rev<=rev&&(!e.removed_rev||e.removed_rev>rev)&&pos[e.from]&&pos[e.to]).map(e=>{const a=pos[e.to],b=pos[e.from],x1=a.x+NW,y1=a.y+NH/2,x2=b.x,y2=b.y+NH/2,mx=(x1+x2)/2;return `<path class="edge${e.added_rev>prev?" tl-new":""}" d="M${x1} ${y1}C${mx} ${y1} ${mx} ${y2} ${x2} ${y2}" marker-end="url(#tl-arrow)"/>`}).join("");
  const nodes=vis.map(x=>{const p=pos[x.id],s=tlStateAt(x,rev),fresh=x.added_rev>prev,score=(x.scores||[]).filter(c=>c.rev<=rev).pop();
    const shape=x.kind==="note"?`<path class="tl-shape" d="M${p.x} ${p.y}h${NW-14}l14 14v${NH-14}h-${NW}z"/>`:`<rect class="tl-shape" x="${p.x}" y="${p.y}" width="${NW}" height="${NH}" rx="${x.kind==="goal"?18:6}"/>`;
    return `<g class="tl-node ${esc(x.kind)} ${esc(s)}${fresh?" tl-new":""}"><title>${esc(`${x.kind} ${x.title}: ${s}`)}</title>${shape}<text x="${p.x+10}" y="${p.y+22}" class="t">${esc(String(x.title).slice(0,26))}</text><text x="${p.x+10}" y="${p.y+42}" class="s">${esc(x.kind)} · ${esc(s)}${score?` · ${esc(String(score.value))}`:""}</text></g>`}).join("");
  const all=Object.values(pos),w=Math.max(...all.map(p=>p.x))+NW+24,h=Math.max(...all.map(p=>p.y))+NH+24;
  const at=idx?E[idx-1]:null;
  const controls=`<div class="tl-controls"><button type="button" class="secondary small" data-tl="start" aria-label="To the start">⏮</button><button type="button" class="secondary small" data-tl="back" aria-label="Previous event">◀</button><button type="button" class="small" data-tl="play">${tl.playing?"Pause":"Play"}</button><button type="button" class="secondary small" data-tl="next" aria-label="Next event">▶</button><button type="button" class="secondary small" data-tl="end" aria-label="To the end">⏭</button><label>Speed <select id="tl-speed">${[0.5,1,2,4,8,16].map(s=>`<option value="${s}"${s===tl.speed?" selected":""}>${s}×</option>`).join("")}</select></label><input id="tl-scrub" type="range" min="0" max="${n}" value="${idx}" aria-label="Event index"><span class="muted">event ${idx} of ${n}${at?` · rev ${at.rev} · <time title="${esc(at.at)}">${esc(stamp(at.at))}</time>`:""}</span></div>`;
  const label=e=>{const t=e.title||g.nodes.find(x=>x.id===e.node)?.title||e.node;switch(e.kind){
    case "node.added":return `added ${esc(t)}`;case "node.updated":return `edited ${esc(t)}`;case "node.state":return `${esc(t)} is ${esc(e.state)}`;
    case "edge.added":return `${esc(t)} depends on ${esc(g.nodes.find(x=>x.id===e.target)?.title||e.target)}`;case "edge.removed":return `${esc(t)} no longer depends on ${esc(e.target)}`;
    case "goal.score":return `${esc(t)} scored ${esc(String(e.value))} (${esc(e.version||"")})`;default:return esc(e.kind)}};
  const list=E.map((e,i)=>`<li class="${i<idx?"past":""}${i===idx-1?" current":""}"><a href="${esc(hash("replay",String(i+1)))}" data-tl-idx="${i+1}"><time title="${esc(e.at)}">${esc(stamp(e.at))}</time><span>${label(e)}</span>${e.build?`<code class="muted">${esc(e.build)}</code>`:""}</a></li>`).join("");
  return head+`<section class="panel">${controls}<div class="tl-canvas"><svg class="tl-graph" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" role="img" aria-label="Project graph at event ${idx}"><defs><marker id="tl-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z"/></marker></defs>${edges}${nodes}</svg></div></section><section class="panel"><div class="panel-head"><h2>${icon("history",16)}Events</h2><span class="muted">${n} events</span></div><ol class="tl-list">${list}</ol></section>`;
}
function tlGo(i){
  const n=projectGraph?.events.length||0;
  tl.idx=Math.max(0,Math.min(n,i));
  if(tl.idx>=n&&tl.playing)tlStop();
  history.replaceState(null,"",hash("replay",String(tl.idx)));
  render();
  document.querySelector(".tl-list .current")?.scrollIntoView({block:"nearest"});
}
function tlStop(){tl.playing=false;clearInterval(tl.timer);tl.timer=0}
function tlPlay(){
  tlStop();tl.playing=true;
  if(tl.idx>=(projectGraph?.events.length||0))tl.idx=0;
  tl.timer=setInterval(()=>{if(readRoute()[0]!=="replay"){tlStop();return}tlGo(tl.idx+1)},1000/tl.speed);
  render();
}
document.addEventListener("click",e=>{
  const b=e.target.closest("[data-tl]");
  if(b){const a=b.dataset.tl;if(a==="play")tl.playing?(tlStop(),render()):tlPlay();else{tlStop();tlGo(a==="start"?0:a==="end"?1e9:a==="back"?tl.idx-1:tl.idx+1)}return}
  const l=e.target.closest("[data-tl-idx]");
  if(l){e.preventDefault();tlStop();tlGo(Number(l.dataset.tlIdx))}
});
document.addEventListener("input",e=>{if(e.target.id==="tl-scrub"){tlStop();tlGo(Number(e.target.value))}});
document.addEventListener("change",e=>{if(e.target.id==="tl-speed"){tl.speed=Number(e.target.value)||1;if(tl.playing)tlPlay()}});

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

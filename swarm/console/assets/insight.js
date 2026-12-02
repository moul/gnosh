// The advanced read-only views: Mem, History, Log, Doctor, Graph, Metrics.
// Each is a hash route (#/mem/..., #/history/...), so a view can be linked.
// They read the console's GET routes under /console/v1/ and refresh live.
const insightSections=["mem","history","log","doctor","graph","metrics"];
const insight={data:{},error:{},busy:{},log:{entries:[],last:0,key:"",follow:true,level:"",mission:"",session:"",q:""},hist:{key:"",state:null,rev:0},view:{key:"",x:0,y:0,k:1}};
const memChip={open:"open",doing:"active",done:"done",dropped:"dropped",blocked:"blocked",waiting:"waiting"};
async function getJSON(path){
  const r=await fetch(path,{cache:"no-store",signal:AbortSignal.timeout(6000)});
  const body=await r.json().catch(()=>({}));
  if(!r.ok)throw Error(body.error||`HTTP ${r.status}`);
  return body;
}
function routeKey(parts){return parts.join("/")}
// refreshInsight loads what the current view needs, then renders if it changed.
async function refreshInsight(){
  const parts=readRoute(),section=parts[0];
  if(!insightSections.includes(section)||offline||insight.busy[section])return;
  insight.busy[section]=true;
  const before=JSON.stringify([insight.data[section],insight.error[section],insight.hist.state,insight.log.entries.length]);
  try{
    if(section==="mem")insight.data.mem=await getJSON("/console/v1/mem");
    if(section==="doctor")insight.data.doctor=await getJSON("/console/v1/doctor");
    if(section==="metrics")insight.data.metrics=await getJSON("/console/v1/metrics");
    if(section==="history"){
      const mission=parts[1]&&parts[1]!=="all"?parts[1]:"";
      insight.data.history=await getJSON("/console/v1/history?"+new URLSearchParams(mission?{mission}:{}));
      const head=insight.data.history.head,rev=Math.min(Number(parts[2])||head,head);
      if(insight.hist.key!==`${rev}`||!insight.hist.state){insight.hist.state=await getJSON("/console/v1/history/state?rev="+rev);insight.hist.key=`${rev}`;}
    }
    if(section==="log")await refreshLog();
    insight.error[section]="";
  }catch(e){insight.error[section]=String(e.message||e)}
  finally{insight.busy[section]=false}
  const after=JSON.stringify([insight.data[section],insight.error[section],insight.hist.state,insight.log.entries.length]);
  if(before!==after&&readRoute()[0]===section)render();
}
async function refreshLog(){
  const L=insight.log,key=[L.level,L.mission,L.session,L.q].join("|");
  if(key!==L.key){L.key=key;L.entries=[];L.last=0;}
  if(!L.follow&&L.entries.length)return;
  const q={after:String(L.last),limit:"500"};
  for(const k of ["level","mission","session","q"])if(L[k])q[k]=L[k];
  const b=await getJSON("/console/v1/logs?"+new URLSearchParams(q));
  L.entries=L.entries.concat(b.entries).slice(-1000);L.last=b.last;L.capacity=b.capacity;
}
setInterval(refreshInsight,2000);
function insightView(parts){
  const section=parts[0];
  if(offline)return hero(sectionTitle[section],"")+empty("This view reads a live console; the offline export carries only the demo journal.");
  const err=insight.error[section];
  const body={mem:memView,history:historyView,log:logView,doctor:doctorView,graph:graphView,metrics:metricsView}[section](parts);
  return err?body.replace("<!--error-->",`<p class="notice">${icon("question",16)} ${esc(err)}</p>`):body;
}
const sectionTitle={mem:"Mem",history:"History",log:"Log",doctor:"Doctor",graph:"Graph explorer",metrics:"Metrics"};
const loading=what=>empty(`Loading ${what}…`);

// ---------------------------------------------------------------- Mem
function memView(parts){
  const views=insight.data.mem;
  const head=hero("Mem","Each mission is one gnosh project: its todos as frames, the sessions that hold them, and the thoughts, facts and rules they keep.")+"<!--error-->";
  if(!views)return head+loading("mem");
  if(!views.length)return head+empty("No mission in the store yet.");
  const mission=views.find(v=>v.mission===parts[1])||views.find(v=>v.sessions.some(s=>s.state==="working"))||views[0];
  const session=parts[2]&&parts[2]!=="all"?parts[2]:"",todo=parts[3]||"";
  const sessions=views.flatMap(v=>v.sessions.map(s=>({...s,mission:v.mission})));
  const sessionList=`<div class="session-list">${sessions.length?sessions.map(s=>routeLink(["mem",s.mission,s.id],`<span class="dot ${s.state==="working"?"green":"grey"}"></span><span><code>${esc(s.id.slice(0,16))}</code><small>${esc(s.mission)} · ${s.holds.length?`holds ${esc(s.holds.join(", "))}`:esc(s.state)}</small></span>`,"session-pick"+(s.id===session?" chosen":""))).join(""):empty("No session has started.")}</div>`;
  const tabs=`<div class="tabs">${views.map(v=>routeLink(["mem",v.mission],`${esc(v.mission)} <span>${v.done}/${v.done+v.open}</span>`,v.mission===mission.mission?"current":"")).join("")}</div>`;
  const row=(t,depth)=>{
    const held=t.held_by?`<span class="hold-tag${t.held_by===session?" mine":""}">${icon("lock",12)} held by ${esc(t.held_by.slice(0,16))}</span>`:"";
    const par=t.parallel?`<span class="par-tag" title="Its todos may be done at once, by any session">parallel</span>`:"";
    const thoughts=(t.thoughts||[]).map(n=>`<div class="thought">${icon("question",12)} <code>${esc(n.name)}</code> ${esc(n.text)}</div>`).join("");
    const result=t.result?`<div class="pop">→ ${esc(t.result)}</div>`:"";
    return `<div id="todo-${esc(t.id)}" class="mem-row${t.id===todo?" chosen":""}${t.held_by&&t.held_by===session?" mine":""}" style="--depth:${depth}"><div class="mem-line">${stateChip(memChip[t.state]||t.state)}<code>${esc(t.id)}</code><strong>${esc(t.title)}</strong>${par}${held}</div>${result}${thoughts}</div>`+(t.todos||[]).map(c=>row(c,depth+1)).join("");
  };
  const notes=(title,list,ic)=>`<section class="panel">${panelHead(ic,title,`<span class="count-pill">${list.length}</span>`)}${list.length?`<dl class="notes">${list.map(n=>`<dt><code>${esc(n.name)}</code></dt><dd>${esc(n.text)}${n.by?`<small>set by ${esc(n.by.slice(0,16))}</small>`:""}</dd>`).join("")}</dl>`:empty("None kept.")}</section>`;
  return head+`<div class="insight-split"><div><section class="panel">${panelHead("sessions","Sessions",`<span class="count-pill">${sessions.length}</span>`)}${sessionList}</section></div><div>${tabs}<section class="panel">${panelHead("tree","Todos of "+mission.mission,`<span class="muted">rev ${mission.revision} · ${mission.open} open · ${mission.done} done</span>`)}<div class="mem-list">${mission.todos.map(t=>row(t,0)).join("")}</div></section><div class="two">${notes("Facts",mission.facts,"book")}${notes("Rules",mission.rules,"flag")}</div></div></div>`;
}

// ---------------------------------------------------------------- History
function historyView(parts){
  const h=insight.data.history,mission=parts[1]&&parts[1]!=="all"?parts[1]:"";
  const head=hero("History","Every journal entry in order. Drag the scrubber to replay the store at any revision.")+"<!--error-->";
  if(!h)return head+loading("the journal");
  const entries=h.entries,headRev=h.head,rev=Math.min(Number(parts[2])||headRev,headRev);
  const filter=`<div class="tabs">${[["all","All missions"],...[...model.missions.keys()].map(id=>[id,id])].map(([id,label])=>routeLink(["history",id,parts[2]],esc(label),(mission||"all")===id?"current":"")).join("")}</div>`;
  const scrub=`<div class="scrubber"><label for="rev-scrub" class="field-label">Revision <b id="rev-out">${rev}</b> of ${headRev}</label><input id="rev-scrub" type="range" min="1" max="${Math.max(1,headRev)}" value="${rev}" data-mission="${esc(mission||"all")}">${routeLink(["history",mission||"all"],"Follow the head","secondary")}</div>`;
  const st=insight.hist.state;
  let replay=loading("the replay");
  if(st){
    const ms=Object.values(st.missions).filter(m=>!mission||m.id===mission).sort((a,b)=>a.id.localeCompare(b.id));
    const known=id=>[...(model.missions.get(id)?.frames.keys()||[])];
    replay=ms.map(m=>{
      const ids=[...new Set([...known(m.id),...Object.keys(m.actions)])];
      const cells=ids.map(id=>{const a=m.actions[id]||{status:"pending"};const s={pending:"open",starting:"active",running:"active",succeeded:"done",failed:"failed",blocked:"blocked"}[a.status]||"open";return `<div class="replay-cell" title="${esc(id+": "+a.status+(a.error?" · "+a.error:""))}">${stateChip(s)}<code>${esc(id)}</code></div>`}).join("");
      return `<div class="replay-mission"><strong>${esc(m.id)}</strong><span class="muted">mission rev ${m.revision}</span><div class="replay-grid">${cells}</div></div>`;
    }).join("")||empty("Nothing had happened at this revision.");
  }
  const rows=entries.slice().reverse().slice(0,400).map(e=>`<tr class="${e.rev>rev?"future":e.rev===rev?"current":""}"><td>${routeLink(["history",mission||"all",String(e.rev)],`<code>${e.rev}</code>`,"mono-link")}</td><td><time>${esc(stamp(e.at))}</time></td><td><code>${esc(e.kind)}</code></td><td>${routeLink(["history",e.mission],esc(e.mission),"muted-link")}${e.action?` / <code>${esc(e.action)}</code>`:""}</td><td>${e.from?`${esc(e.from)} → `:""}<b>${esc(e.to||"")}</b></td><td class="wrap">${esc(e.error||e.result||"")}</td></tr>`).join("");
  return head+filter+`<section class="panel">${panelHead("clock","Replay at revision "+rev)}${scrub}<div class="replay">${replay}</div></section><section class="panel">${panelHead("list","Journal",`<span class="count-pill">${entries.length}</span>`)}<div class="table-wrap"><table><thead><tr><th>Rev</th><th>Time</th><th>Kind</th><th>Mission / todo</th><th>Change</th><th>Detail</th></tr></thead><tbody>${rows||`<tr><td colspan="6">${empty("No entry.")}</td></tr>`}</tbody></table></div></section>`;
}
let scrubTimer=0;
document.addEventListener("input",event=>{
  if(event.target.id==="rev-scrub"){
    document.getElementById("rev-out").textContent=event.target.value;
    clearTimeout(scrubTimer);
    scrubTimer=setTimeout(()=>{location.hash=hash("history",event.target.dataset.mission,event.target.value)},120);
  }
  const f=event.target.dataset?.logFilter;
  if(f){insight.log[f]=event.target.value;clearTimeout(scrubTimer);scrubTimer=setTimeout(refreshInsight,250);}
});

// ---------------------------------------------------------------- Log
function logView(){
  const L=insight.log;
  const head=hero("Log","swarmd, driver and console lines, kept in a bounded in-memory ring.")+"<!--error-->";
  const opt=(v,label,cur)=>`<option value="${esc(v)}"${v===cur?" selected":""}>${esc(label)}</option>`;
  const bar=`<div class="log-bar"><select data-log-filter="level" aria-label="Level">${opt("","All levels",L.level)}${["info","warn","error"].map(l=>opt(l,l+" and above",L.level)).join("")}</select><select data-log-filter="mission" aria-label="Mission">${opt("","All missions",L.mission)}${[...model.missions.keys()].map(m=>opt(m,m,L.mission)).join("")}</select><input id="log-session" data-log-filter="session" placeholder="Session" value="${esc(L.session)}" aria-label="Session"><input id="log-q" data-log-filter="q" placeholder="Search text" value="${esc(L.q)}" aria-label="Text"><button type="button" class="secondary" data-follow aria-pressed="${L.follow}">${L.follow?"Following":"Paused"}</button><span class="muted">${L.entries.length} lines · ring of ${L.capacity??"?"}</span></div>`;
  const rows=L.entries.map(e=>`<div class="log-line ${esc(e.level)}"><time>${esc(stamp(e.at))}</time><span class="lvl">${esc(e.level)}</span><span class="src">${esc(e.source)}</span><span class="where">${esc([e.mission,e.action].filter(Boolean).join("/"))}</span><span class="msg">${esc(e.message)}${e.session?` <code>${esc(e.session.slice(0,16))}</code>`:""}</span></div>`).join("");
  return head+`<section class="panel">${bar}<div class="log-box" id="log-box">${rows||empty("No line matches.")}</div></section>`;
}
document.addEventListener("click",event=>{
  if(event.target.closest("[data-follow]")){insight.log.follow=!insight.log.follow;render();refreshInsight();}
});

// ---------------------------------------------------------------- Doctor
function doctorView(){
  const d=insight.data.doctor;
  const head=hero("Doctor","One line per check. Each line that is not green names its fix.",d?`<span class="doctor-badge ${esc(d.status)}">${esc(d.status)}</span>`:"")+"<!--error-->";
  if(!d)return head+loading("the checks");
  return head+`<section class="panel">${panelHead("pulse","Checks",`<a class="text-link" href="/console/v1/doctor">JSON</a>`)}<ul class="checks">${d.checks.map(c=>`<li class="check ${esc(c.status)}" data-check="${esc(c.id)}"><span class="dot ${esc(c.status)}"></span><div><strong>${esc(c.title)}</strong><p>${esc(c.detail)}</p>${c.fix?`<p class="fix">${icon("prompt",13)} Fix: ${esc(c.fix)}</p>`:""}</div><code>${esc(c.id)}</code></li>`).join("")}</ul></section><p class="muted">Checked at ${esc(stamp(d.now))} UTC.</p>`;
}

// ---------------------------------------------------------------- Graph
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
function graphView(parts){
  const mission=model.missions.get(parts[1]);
  const head=hero("Graph explorer",mission?`${mission.title}: its todos, their dependencies and the parallel branches. Drag to pan, scroll to zoom, click a todo for its mem.`:"The roadmap as a graph of graphs: objectives order the missions; click a mission to open its subgraph.");
  let nodes=[],edges=[];
  if(!mission){
    const owner={};
    for(const o of model.objectives.values())for(const m of o.missions||[])owner[m]=o;
    const ids=[...model.missions.keys()],deps={};
    for(const id of ids){deps[id]=(owner[id]?.requires||[]).flatMap(r=>model.objectives.get(r)?.missions||[]);}
    const pos=layout(ids,deps);
    nodes=ids.map(id=>{const m=model.missions.get(id),fr=[...m.frames.values()];return {id,x:pos[id].x,y:pos[id].y,title:m.title,sub:`${owner[id]?.id||""} · ${fr.filter(f=>f.state==="done").length}/${fr.length} todos`,state:missionState(m),href:hash("graph",id)}});
    for(const id of ids)for(const d of deps[id])edges.push({from:d,to:id,kind:"dep"});
  }else{
    const frames=[...mission.frames.values()],ids=frames.map(f=>f.id),deps={};
    frames.forEach(f=>deps[f.id]=f.depends||[]);
    const pos=layout(ids,deps);
    nodes=frames.map(f=>({id:f.id,x:pos[f.id].x,y:pos[f.id].y,title:f.title||f.id,sub:f.id,state:f.state,href:hash("mem",mission.id,"all",f.id)}));
    frames.forEach(f=>{(f.depends||[]).forEach(d=>edges.push({from:d,to:f.id,kind:"dep"}));if(f.parent&&!(f.depends||[]).includes(f.parent))edges.push({from:f.parent,to:f.id,kind:"parent"});});
  }
  const byId=Object.fromEntries(nodes.map(n=>[n.id,n])),NW=190,NH=62;
  const key=parts[1]||"";
  if(insight.view.key!==key)Object.assign(insight.view,{key,x:0,y:0,k:1});
  const v=insight.view;
  const edgeSvg=edges.filter(e=>byId[e.from]&&byId[e.to]).map(e=>{const a=byId[e.from],b=byId[e.to],x1=a.x+NW,y1=a.y+NH/2,x2=b.x,y2=b.y+NH/2,mx=(x1+x2)/2;return `<path class="edge ${e.kind}" d="M${x1} ${y1}C${mx} ${y1} ${mx} ${y2} ${x2-4} ${y2}" marker-end="url(#arrow)"/>`}).join("");
  const nodeSvg=nodes.map(n=>`<a href="${esc(n.href)}" class="gnode ${esc(n.state)}"><rect x="${n.x}" y="${n.y}" width="${NW}" height="${NH}" rx="8"/><text x="${n.x+12}" y="${n.y+24}" class="t">${esc(String(n.title).slice(0,26))}</text><text x="${n.x+12}" y="${n.y+44}" class="s">${esc(String(n.sub).slice(0,30))} · ${esc(n.state)}</text></a>`).join("");
  const crumbs=`<div class="mission-context">${routeLink(["graph"],icon("roadmap",15)+" Roadmap","dep-link")}${mission?` <span class="slash">/</span> <strong>${esc(mission.title)}</strong> ${routeLink(["mem",mission.id],"Open its mem","secondary")}`:""}<span class="muted" style="margin-left:auto">solid: depends on · dashed: parent frame · same column: parallel branches</span><button type="button" class="secondary" data-zoom="reset">Reset view</button></div>`;
  return head+crumbs+`<section class="panel graph-panel"><svg id="explorer" viewBox="0 0 1200 560" role="img" aria-label="Graph"><defs><marker id="arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0L8 4L0 8z" fill="#6e9579"/></marker></defs><g id="explorer-g" transform="translate(${v.x} ${v.y}) scale(${v.k})">${edgeSvg}${nodeSvg}</g></svg></section>`;
}
function bindExplorer(){
  const svg=document.getElementById("explorer");
  if(!svg||svg.dataset.bound)return;
  svg.dataset.bound="1";
  const g=document.getElementById("explorer-g"),v=insight.view,apply=()=>g.setAttribute("transform",`translate(${v.x} ${v.y}) scale(${v.k})`);
  const scale=()=>1200/svg.getBoundingClientRect().width;
  svg.addEventListener("wheel",e=>{e.preventDefault();const r=svg.getBoundingClientRect(),s=scale(),px=(e.clientX-r.left)*s,py=(e.clientY-r.top)*s,k=Math.min(3,Math.max(.3,v.k*(e.deltaY<0?1.12:1/1.12)));v.x=px-(px-v.x)*k/v.k;v.y=py-(py-v.y)*k/v.k;v.k=k;apply();},{passive:false});
  let drag=null;
  svg.addEventListener("pointerdown",e=>{if(e.target.closest("a"))return;drag={x:e.clientX,y:e.clientY,vx:v.x,vy:v.y};svg.setPointerCapture(e.pointerId);});
  svg.addEventListener("pointermove",e=>{if(!drag)return;const s=scale();v.x=drag.vx+(e.clientX-drag.x)*s;v.y=drag.vy+(e.clientY-drag.y)*s;apply();});
  svg.addEventListener("pointerup",()=>drag=null);
}
document.addEventListener("click",event=>{
  if(event.target.closest("[data-zoom]")){Object.assign(insight.view,{x:0,y:0,k:1});render();}
});

// ---------------------------------------------------------------- Metrics
function metricsView(){
  const m=insight.data.metrics;
  const head=hero("Metrics","Missions and todos by state, throughput, latency, retries and worker use, from the journal.")+"<!--error-->";
  if(!m)return head+loading("the series");
  const S=m.samples,times=S.map(s=>Date.parse(s.at));
  const by=(field,keys)=>keys.map(k=>({name:k,color:chartColors[k],values:S.map(s=>s[field][k]||0)}));
  const delta=S.map((s,i)=>i?s.done-S[i-1].done:s.done);
  const tiles=[[m.latency.p50.toFixed(1)+" s","Todo latency p50"],[m.latency.p90.toFixed(1)+" s","Todo latency p90"],[m.done_last_minute,"Done in the last minute"],[Math.round(m.utilisation*100)+" %","Worker utilisation"],[m.totals.retries,"Retries"],[m.totals.failed,"Failures"]];
  const chart=(title,ic,body)=>`<section class="panel">${panelHead(ic,title)}<div class="chart-wrap">${body}</div></section>`;
  return head+`<div class="stats six">${tiles.map(([v,l])=>`<div class="stat plain"><div><strong>${esc(v)}</strong><span>${esc(l)}</span></div></div>`).join("")}</div><div class="two">`+
    chart("Todos by state","tree",timeChart({times,series:by("todos",["pending","running","succeeded","failed","blocked"]),label:"Todos by state"}))+
    chart("Missions by state","mission",timeChart({times,series:by("missions",["pending","running","succeeded","failed"]),label:"Missions by state"}))+
    chart("Throughput: todos done per sample","pulse",timeChart({times,bars:true,series:[{name:"done",color:chartColors.done,values:delta}],label:"Throughput"}))+
    chart("Retries and failures (cumulative)","drop",timeChart({times,series:[{name:"retries",color:chartColors.retries,values:S.map(s=>s.retries)},{name:"failures",color:chartColors.failed,values:S.map(s=>s.failed)}],label:"Retries and failures"}))+
    chart("Worker utilisation","sessions",timeChart({times,max:1,format:v=>Math.round(v*100)+" %",series:[{name:`active of ${m.workers}`,color:chartColors.utilisation,values:S.map(s=>m.workers?Math.min(1,s.active/m.workers):0)}],label:"Worker utilisation"}))+
    `<section class="panel">${panelHead("clock","Todo latency")}<p class="latency">${m.latency.count} finished todos · p50 <b>${m.latency.p50.toFixed(1)} s</b> · p90 <b>${m.latency.p90.toFixed(1)} s</b> · max <b>${m.latency.max.toFixed(1)} s</b></p></section></div>`;
}

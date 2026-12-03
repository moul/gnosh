// The advanced read-only views: Mem, History, Log, Doctor, Graph, Metrics.
// Each is a hash route (#/mem/..., #/history/...), so a view can be linked.
// They read the console's GET routes under /console/v1/ and refresh live.
//
// Routes owned here:
//   #/mem/<mission>/<session|all>/<todo|->/<rev>   the mem tree of a mission; with
//        a session, its stack of mem frames; <rev> replays that stack at a
//        revision ("-" stands for "no todo chosen"). #/mem/m/s/todo still works.
//   #/history/<mission|all>/<rev>/<rev2>            replay at rev; with rev2, the
//        actions whose status changed between rev and rev2.
//   #/log, #/log/line/<seq> (permalink), #/log/<level|mission|session|source|q>/<value>
//   #/doctor
const insightSections=["mem","history","log","doctor","graph","metrics"];
const insight={data:{},aux:{},error:{},busy:{},pending:false,dragging:false,skew:0,
  log:{entries:[],last:0,key:"",follow:true,level:"",mission:"",session:"",q:"",hashApplied:""},
  hist:{key:"",state:null,rev:0,key2:"",state2:null,fetchedAt:0,mkey:"",cache:new Map()}};
const memChip={open:"open",doing:"active",done:"done",dropped:"dropped",blocked:"blocked",waiting:"waiting",failed:"failed"};
async function getJSON(path, {global=false}={}){
  const r=await fetch(global?path:apiURL(path),{cache:"no-store",signal:AbortSignal.timeout(6000)});
  const body=await r.json().catch(()=>({}));
  if(!r.ok)throw Error(body.error||`HTTP ${r.status}`);
  if(body&&typeof body.now==="string"&&Number.isFinite(Date.parse(body.now)))insight.skew=Date.parse(body.now)-Date.now();
  return body;
}
function routeKey(parts){return parts.join("/")}
// refreshInsight loads what the current view needs, then renders if it changed.
async function refreshInsight(){
  const parts=readRoute(),section=parts[0];
  if(!model.stream||!insightSections.includes(section)||offline||insight.busy[section])return;
  insight.busy[section]=true;
  const snap=()=>JSON.stringify([insight.data[section],insight.aux[section],insight.error[section],
    section==="history"?[insight.hist.key,insight.hist.key2,insight.hist.state,insight.hist.state2]:0,
    section==="log"?insight.log.last+":"+insight.log.entries.length:0]);
  const before=snap();
  try{
    if(section==="mem")await loadMem(parts);
    if(section==="doctor")await loadDoctor();
    if(section==="history")await loadHistory(parts);
    if(section==="log")await refreshLog();
    if(sectionLoaders[section])await sectionLoaders[section](parts);
    insight.error[section]="";
  }catch(e){insight.error[section]=String(e.message||e)}
  finally{insight.busy[section]=false}
  const now=readRoute();
  if(now[0]!==section)return;
  if(before!==snap())renderSoon();
  // The route moved on while this load ran: load again for the new one.
  if(routeKey(now)!==routeKey(parts))refreshInsight();
}
// renderSoon re-renders unless the reader is selecting text or dragging a
// slider in the page; it then waits until they are done.
function renderSoon(){
  const sel=getSelection();
  if(insight.dragging||(sel&&!sel.isCollapsed&&document.getElementById("main").contains(sel.anchorNode))){insight.pending=true;return}
  insight.pending=false;render();
}
document.addEventListener("selectionchange",()=>{if(insight.pending&&!insight.dragging&&getSelection().isCollapsed)renderSoon()});
let sliderPointer=null;
document.addEventListener("pointerdown",e=>{
  if(e.target.matches?.('input[type="range"]')){sliderPointer=e.pointerId;insight.dragging=true}
});
function releaseSlider(e){
  if(e.pointerId!==sliderPointer)return;
  sliderPointer=null;insight.dragging=false;if(insight.pending)setTimeout(renderSoon,50);
}
document.addEventListener("pointerup",releaseSlider);
document.addEventListener("pointercancel",releaseSlider);
// goQuiet moves to a route without a new browser history entry (players).
function goQuiet(h){history.replaceState(null,"",h);render();refreshInsight()}
setInterval(refreshInsight,2000);
function insightView(parts){
  const section=parts[0];
  if(offline&&!["overview","live","graph","timeline","run"].includes(section))return hero(sectionTitle[section],"")+empty("This view reads a live console; the offline export carries only the demo journal.");
  const err=insight.error[section];
  const body=sectionViews[section](parts);
  return err?body.replace("<!--error-->",`<p class="notice">${icon("question",16)} ${esc(err)}</p>`):body;
}
const sectionTitle={mem:"Mem",history:"History",log:"Log",doctor:"Doctor",graph:"Graph explorer",metrics:"Metrics"};
// Registry: a later file adds a section with
//   insightSections.push(key); sectionTitle[key]=...; sectionViews[key]=fn(parts)->html;
//   sectionLoaders[key]=async parts=>{...store into insight.data...};
// graph and metrics register from graphs.js; todo, worker, session and attempts from exec.js.
// sectionAfter[key]=fn(parts) runs after each render of that section.
const sectionViews={mem:p=>memView(p),history:p=>historyView(p),log:p=>logView(p),doctor:p=>doctorView(p)};
const sectionLoaders={};
const sectionAfter={};
const loading=what=>empty(`Loading ${what}…`);
// Runs once per hash: scrolls a linked row into view without fighting the reader later.
let scrolledFor="";
function scrollOnce(el,box){
  if(!el||scrolledFor===location.hash)return;
  scrolledFor=location.hash;
  if(box)box.scrollTop=el.offsetTop-box.offsetTop-box.clientHeight/2;
  else el.scrollIntoView({block:"center"});
}
function insightAfterRender(section,parts){
  if(section==="mem"&&memRoute(parts).todo)scrollOnce(document.getElementById("todo-"+memRoute(parts).todo));
  if(section==="log"&&parts[1]==="line")scrollOnce(document.getElementById("log-"+parts[2]),document.getElementById("log-box"));
  sectionAfter[section]?.(parts);
}
// A small coloured strip of note panels: facts, thoughts, rules.
function notePanel(title,list,ic,extra=""){
  list=list||[];
  return `<section class="panel">${panelHead(ic,title,`<span class="count-pill">${list.length}</span>`)}${list.length?`<dl class="notes">${list.map(n=>`<dt><code>${esc(n.name)}</code></dt><dd>${esc(n.text)}${n.by?`<small>set by ${sessionLinkTo(n.by)}</small>`:""}${n.todo?`<small>on ${todoLink(extra,n.todo)}</small>`:""}</dd>`).join("")}</dl>`:empty("None kept.")}</section>`;
}

// ---------------------------------------------------------------- Mem
const memUI={collapsed:new Set(),q:"",play:0};
function memRoute(parts){
  return {mission:parts[1]||"",session:parts[2]&&parts[2]!=="all"?parts[2]:"",todo:parts[3]&&parts[3]!=="-"?parts[3]:"",rev:Number(parts[4])||0};
}
async function loadMem(parts){
  insight.data.mem=await getJSON("/console/v1/mem");
  const r=memRoute(parts);
  if(!r.session||!r.mission)return;
  const q={session:r.session};
  if(r.rev)q.rev=String(r.rev);
  const stack=await getJSON(`/console/v1/mem/${encodeURIComponent(r.mission)}/stack?`+new URLSearchParams(q));
  const A=insight.aux.mem,same=A&&A.mission===r.mission&&A.session===r.session;
  // prev is the stack shown before this one, so the view can mark what changed.
  const prev=same?(A.stack.rev!==stack.rev?A.stack:A.prev):null;
  insight.aux.mem={mission:r.mission,session:r.session,stack,prev};
}
function memTodoWalk(list,fn,depth=0,parent=null){for(const t of list||[]){fn(t,depth,parent);memTodoWalk(t.todos,fn,depth+1,t)}}
function memView(parts){
  const views=insight.data.mem,r=memRoute(parts);
  const head=hero("Mem","Each mission is one gnosh project: its todos as frames, the sessions that hold them, and the thoughts, facts and rules they keep.")+"<!--error-->";
  if(!views)return head+loading("mem");
  if(!views.length)return head+empty("No mission in the store yet.");
  const mission=views.find(v=>v.mission===r.mission)||views.find(v=>v.sessions.some(s=>s.state!=="ended"))||views[0];
  const session=r.session,todo=r.todo,M=mission.mission;
  const sessions=views.flatMap(v=>v.sessions.map(s=>({...s,mission:v.mission})));
  const sessionList=`<div class="session-list">${sessions.length?sessions.map(s=>`<div class="session-pick-row kb-row">${routeLink(["mem",s.mission,s.id],`<span class="dot ${s.state==="working"?"green":"grey"}"></span><span><code>${esc(s.id.slice(0,16))}</code><small>${esc(s.mission)} · ${s.state==="waiting"?"Needs input · ":""}${s.holds.length?`holds ${esc(s.holds.join(", "))}`:esc(s.state)} · ${s.frames??0} frames</small></span>`,"session-pick"+(s.id===session?" chosen":""))}${sessionLinkTo(s.id,icon("session",14),"icon-link")}</div>`).join(""):empty("No session has started.")}</div>`;
  const tabs=`<div class="tabs">${views.map(v=>routeLink(["mem",v.mission],`${esc(v.mission)} <span>${v.done}/${v.done+v.open}</span>`,v.mission===M?"current":"")).join("")}</div>`;
  // Search: a todo shows when it or one of its descendants matches.
  const q=memUI.q.trim().toLowerCase(),hits=new Set(),shown=new Set();
  const text=t=>[t.id,t.title,t.prompt,t.kind,t.state,t.held_by,t.result,t.error,...(t.thoughts||[]).map(n=>n.name+" "+n.text)].join(" ").toLowerCase();
  const mark=t=>{let any=!q||text(t).includes(q);if(q&&any)hits.add(t.id);for(const c of t.todos||[])if(mark(c))any=true;if(any)shown.add(t.id);return any};
  mission.todos.forEach(mark);
  let total=0;memTodoWalk(mission.todos,()=>total++);
  const thoughts=[];memTodoWalk(mission.todos,t=>(t.thoughts||[]).forEach(n=>thoughts.push({...n,todo:t.id})));
  const row=(t,depth)=>{
    if(!shown.has(t.id))return "";
    const kids=t.todos||[],key=M+" :: "+t.id,closed=!q&&memUI.collapsed.has(key);
    const toggle=kids.length?`<button type="button" class="tree-toggle${closed?"":" open"}" data-mem-toggle="${esc(key)}" aria-expanded="${!closed}" aria-label="${closed?"Expand":"Collapse"} ${esc(t.id)}">${icon("chevron",12)}</button>`:`<span class="tree-toggle"></span>`;
    const held=t.held_by?routeLink(["mem",M,t.held_by],`${icon("lock",12)} held by ${esc(t.held_by.slice(0,16))}`,`hold-tag${t.held_by===session?" mine":""}`):"";
    const par=t.parallel?`<span class="par-tag" title="Its todos may be done at once, by any session">parallel</span>`:"";
    const deps=(t.depends_on||[]).length?`<span class="muted">after ${t.depends_on.map(d=>todoLink(M,d)).join(", ")}</span>`:"";
    const thoughtList=(t.thoughts||[]).map(n=>`<div class="thought">${icon("question",12)} <code>${esc(n.name)}</code> ${esc(n.text)}</div>`).join("");
    const result=t.result?`<div class="pop">→ ${esc(t.result)}</div>`:"";
    const error=t.error?`<div class="pop err">${esc(t.error)}</div>`:"";
    const hidden=closed?`<span class="count-pill" title="Collapsed">+${kids.length}</span>`:"";
    return `<div id="todo-${esc(t.id)}" class="mem-row kb-row${t.id===todo?" chosen":""}${t.held_by&&t.held_by===session?" mine":""}${hits.has(t.id)?" hit":""}" style="--depth:${depth}"><div class="mem-line">${toggle}${stateChip(memChip[t.state]||t.state)}${routeLink(["mem",M,session||"all",t.id],`<code>${esc(t.id)}</code>`,"mono-link")}<strong>${esc(t.title)}</strong>${t.kind?`<span class="kind-tag">${esc(t.kind)}</span>`:""}${par}${held}${hidden}${deps}${todoLink(M,t.id,icon("todo",13)+"Execution","row-action")}</div>${result}${error}${thoughtList}</div>`+(closed?"":kids.map(c=>row(c,depth+1)).join(""));
  };
  const treeTools=`<div class="tree-tools"><label class="search-box">${icon("search",14)}<input id="mem-q" data-search type="search" placeholder="Filter todos, prompts, thoughts" value="${esc(memUI.q)}" aria-label="Filter the todos"></label><button type="button" class="secondary small" data-mem-all="open">Expand all</button><button type="button" class="secondary small" data-mem-all="close" data-mission="${esc(M)}">Collapse all</button>${q?`<span class="muted">${hits.size} of ${total} match</span>`:""}</div>`;
  const tree=`<section class="panel">${panelHead("tree","Todos of "+M,`<span class="muted">rev ${mission.revision} · ${mission.open} open · ${mission.done} done</span>`)}${treeTools}<div class="mem-list">${mission.todos.map(t=>row(t,0)).join("")||empty(q?"No todo matches.":"No todo yet.")}</div></section>`;
  const notes=`<div class="three">${notePanel("Facts",mission.facts,"book")}${notePanel("Thoughts",thoughts,"question",M)}${notePanel("Rules",mission.rules,"flag")}</div>`;
  const stack=session?memStackPanel({...r,mission:M}):"";
  return head+`<div class="insight-split"><div><section class="panel">${panelHead("sessions","Sessions",`<span class="count-pill">${sessions.length}</span>`)}${sessionList}</section></div><div>${tabs}${stack}${tree}${notes}</div></div>`;
}
function memStackPanel(r){
  const A=insight.aux.mem,short=r.session.slice(0,16);
  const title=`Mem stack of ${short}`,links=`<span class="panel-links">${sessionLinkTo(r.session,icon("session",14)+"Session page","text-link")}${routeLink(["mem",r.mission],"Close","text-link")}</span>`;
  if(!A||A.mission!==r.mission||A.session!==r.session)return `<section class="panel">${panelHead("mem",title,links)}${loading("the stack")}</section>`;
  const S=A.stack,prev=A.prev,rev=S.rev,head=S.head,events=(S.events||[]).slice().sort((a,b)=>a.rev-b.rev);
  const me=(S.sessions||[]).find(s=>s.id===r.session)||{};
  const lo=Math.max(1,Math.min(me.first_rev||Infinity,events[0]?.rev||Infinity,rev||1));
  const hi=Math.max(lo+1,head||rev||1);
  // What changed: this revision's events, plus the diff with the stack shown before.
  const ids=new Set(S.frames.map(f=>f.id)),pushed=new Set(),popped=new Map();
  events.filter(e=>e.rev===rev).forEach(e=>e.op==="push"?pushed.add(e.frame):popped.set(e.frame,{id:e.frame,title:e.frame,outcome:e.outcome}));
  if(prev){
    S.frames.forEach(f=>{if(!prev.frames.some(p=>p.id===f.id))pushed.add(f.id)});
    prev.frames.forEach(p=>{if(!ids.has(p.id))popped.set(p.id,{...p,outcome:popped.get(p.id)?.outcome})});
  }
  popped.forEach((_,k)=>{if(ids.has(k))popped.delete(k)});
  const small=(label,list,render)=>`<div class="note-mini"><span class="field-label">${label} <b>${list.length}</b></span>${list.length?list.map(render).join(""):`<span class="muted">none</span>`}</div>`;
  const noteRow=n=>`<div><code>${esc(n.name)}</code> ${esc(n.text)}</div>`;
  const card=(f,cls)=>`<article class="stack-card ${cls}" style="--depth:${f.depth??0}"><header><span class="depth-tag" title="Depth">${f.depth??"?"}</span>${stateChip(memChip[f.state]||f.state||"unknown")}<strong>${esc(f.title||f.id)}</strong>${f.depth?todoLink(r.mission,f.id):`<code>${esc(f.id)}</code>`}${f.held?`<span class="hold-tag mine">${icon("lock",12)} held</span>`:""}${cls.includes("pushed")?`<span class="diff-tag add">pushed</span>`:cls.includes("popped")?`<span class="diff-tag del">popped${f.outcome?" · "+esc(f.outcome):""}</span>`:""}<span class="muted rev-span">rev ${f.pushed_rev??"?"}${f.popped_rev?` to ${f.popped_rev}`:""}</span></header>${f.thoughts||f.facts||f.rules||f.holds?`<div class="stack-notes">${small("Facts",f.facts||[],noteRow)}${small("Thoughts",f.thoughts||[],noteRow)}${small("Rules",f.rules||[],noteRow)}${small("Holds",f.holds||[],h=>`<div>${todoLink(r.mission,h)}</div>`)}</div>`:""}</article>`;
  const cards=[...popped.values()].map(f=>card(f,"popped")).join("")+S.frames.slice().reverse().map((f,i)=>card(f,(i===0?"top ":"")+(pushed.has(f.id)?"pushed":""))).join("");
  const base=["mem",r.mission,r.session,r.todo||"-"];
  const scrub=`<div class="scrubber"><button type="button" class="secondary small" data-mem-play aria-pressed="${!!memUI.play}">${icon(memUI.play?"pause":"play",14)}${memUI.play?"Pause":"Play"}</button><label for="mem-scrub" class="field-label">Revision <b id="mem-rev-out">${rev}</b> of ${head}</label><input id="mem-scrub" type="range" min="${lo}" max="${hi}" value="${rev}" data-route="${esc(JSON.stringify(base))}">${r.rev?routeLink(base.slice(0,3),"Follow the head","secondary small"):`<span class="muted">following the head</span>`}</div>`;
  const changed=prev?`<span class="muted">marked against rev ${prev.rev}</span>`:"";
  return `<section class="panel">${panelHead("mem",title,links)}${scrub}${memTimeline(events,lo,hi,rev,base)}<div class="stack-head"><span class="muted">${S.frames.length} frames on the stack at rev ${rev}, top first</span>${changed}</div><div class="stack">${cards||empty("The stack is empty at this revision.")}</div></section>`;
}
// memTimeline draws the push and pop events of a session and its stack depth.
function memTimeline(events,lo,hi,rev,base){
  if(!events.length)return `<p class="empty">No push or pop for this session yet.</p>`;
  const W=800,H=86,L=14,R=14,x=v=>L+(v-lo)/Math.max(1,hi-lo)*(W-L-R);
  let depth=0,maxDepth=1;const steps=[];
  for(const e of events){depth=Math.max(0,depth+(e.op==="push"?1:-1));maxDepth=Math.max(maxDepth,depth);steps.push([e.rev,depth])}
  const y=d=>70-d/maxDepth*44;
  let d=`M${x(lo)} ${y(0)}`,last=0;
  for(const [rv,dp] of steps){d+=`H${x(rv).toFixed(1)}V${y(dp).toFixed(1)}`;last=dp}
  d+=`H${x(hi)}`;
  const marks=events.map(e=>{const cx=x(e.rev).toFixed(1),up=e.op==="push",cls=up?"push":e.outcome==="failed"||e.outcome==="timed_out"?"pop failed":"pop";
    return `<a href="${esc(hash(...base,String(e.rev)))}"><path class="tl-mark ${cls}" d="${up?`M${cx} 4l5 8h-10z`:`M${cx} 82l5-8h-10z`}"><title>rev ${e.rev}: ${esc(e.op)} ${esc(e.frame)}${e.outcome?" ("+esc(e.outcome)+")":""}${e.at?" at "+esc(stamp(e.at)):""}</title></path></a>`}).join("");
  return `<figure class="mem-timeline"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Push and pop timeline, depth ${last} at the end"><line class="tl-axis" x1="${L}" x2="${W-R}" y1="${y(0)}" y2="${y(0)}"/><path class="tl-depth" d="${d}"/><line class="tl-now" x1="${x(rev)}" x2="${x(rev)}" y1="2" y2="${H-2}"/>${marks}<text x="${L}" y="${H-1}" class="tl-label">rev ${lo}</text><text x="${W-R}" y="${H-1}" text-anchor="end" class="tl-label">rev ${hi}</text></svg><figcaption class="legend"><span><i class="lg-push"></i>push</span><span><i class="lg-pop"></i>pop</span><span><i class="lg-fail"></i>pop, failed</span><span><i class="lg-depth"></i>stack depth</span></figcaption></figure>`;
}
function memPlayStep(){
  const p=readRoute(),A=insight.aux.mem;
  if(p[0]!=="mem"||!A||!memRoute(p).session){memStop();return}
  const S=A.stack,cur=memRoute(p).rev||S.rev,revs=(S.events||[]).map(e=>e.rev).filter(v=>v>cur).sort((a,b)=>a-b);
  const next=revs[0];
  if(!next||next>S.head){memStop();render();return}
  goQuiet(hash("mem",p[1],p[2],p[3]||"-",String(next)));
}
// memStart plays the session from its first event, or on from the current revision.
function memStart(){
  memStop();
  const p=readRoute(),A=insight.aux.mem;
  if(!A)return;
  const revs=(A.stack.events||[]).map(e=>e.rev).sort((a,b)=>a-b),cur=memRoute(p).rev;
  memUI.play=setInterval(memPlayStep,900);
  if(revs.length&&(!cur||cur>=revs[revs.length-1]))goQuiet(hash("mem",p[1],p[2],p[3]||"-",String(revs[0])));
}
function memStop(){clearInterval(memUI.play);memUI.play=0}

// ---------------------------------------------------------------- History
const histUI={play:0,speed:1,kinds:new Set(),todo:"",session:"",worker:""};
async function histState(rev){
  const C=insight.hist.cache;
  if(C.has(rev))return C.get(rev);
  const s=await getJSON("/console/v1/history/state?rev="+rev);
  C.set(rev,s);
  if(C.size>300)C.delete(C.keys().next().value);
  return s;
}
async function loadHistory(parts){
  const mission=parts[1]&&parts[1]!=="all"?parts[1]:"",H=insight.hist;
  // While playing, the journal itself is re-read at most every 2 s.
  if(!insight.data.history||H.mkey!==mission||!histUI.play||Date.now()-H.fetchedAt>2000){
    insight.data.history=await getJSON("/console/v1/history?"+new URLSearchParams(mission?{mission}:{}));
    H.fetchedAt=Date.now();H.mkey=mission;
  }
  const head=insight.data.history.head,rev=Math.min(Number(parts[2])||head,head);
  if(H.key!==`${rev}`||!H.state){H.state=await histState(rev);H.key=`${rev}`}
  const rev2=Math.min(Number(parts[3])||0,head);
  if(rev2&&(H.key2!==`${rev2}`||!H.state2)){H.state2=await histState(rev2);H.key2=`${rev2}`}
}
const actionChipState={pending:"open",starting:"active",running:"active",succeeded:"done",failed:"failed",blocked:"blocked",cancelled:"dropped",waiting:"waiting",absent:"unknown"};
const actionChip=status=>`<span class="chip ${actionChipState[status]||"unknown"}">${icon(statusIcon[actionChipState[status]]||"open",13)}${esc(status||"unknown")}</span>`;
function historyView(parts){
  const h=insight.data.history,mission=parts[1]&&parts[1]!=="all"?parts[1]:"",M=mission||"all";
  const head=hero("History","Every journal entry in order. Drag the scrubber or press play to replay the store at any revision; pick a second revision to compare.")+"<!--error-->";
  if(!h)return head+loading("the journal");
  const entries=h.entries,headRev=h.head,rev=Math.min(Number(parts[2])||headRev,headRev),rev2=Math.min(Number(parts[3])||0,headRev);
  const filter=`<div class="tabs">${[["all","All missions"],...[...model.missions.keys()].map(id=>[id,id])].map(([id,label])=>routeLink(["history",id,parts[2]],esc(label),M===id?"current":"")).join("")}</div>`;
  const speeds=[1,2,5,10].map(s=>`<option value="${s}"${histUI.speed===s?" selected":""}>${s}x</option>`).join("");
  const scrub=`<div class="scrubber"><button type="button" class="secondary small" data-hist-play aria-pressed="${!!histUI.play}">${icon(histUI.play?"pause":"play",14)}${histUI.play?"Pause":"Play"}</button><div class="select-wrap"><select id="hist-speed" aria-label="Revisions per second">${speeds}</select></div><label for="rev-scrub" class="field-label">Revision <b id="rev-out">${rev}</b> of ${headRev}</label><input id="rev-scrub" type="range" min="1" max="${Math.max(1,headRev)}" value="${rev}" data-mission="${esc(M)}" data-rev2="${rev2||""}">${routeLink(["history",M],"Follow the head","secondary small")}</div>`;
  const st=insight.hist.state;
  let replay=loading("the replay");
  if(st){
    const ms=Object.values(st.missions).filter(m=>!mission||m.id===mission).sort((a,b)=>a.id.localeCompare(b.id));
    const known=id=>[...(model.missions.get(id)?.frames.keys()||[])];
    replay=ms.map(m=>{
      const ids=[...new Set([...known(m.id),...Object.keys(m.actions)])];
      const cells=ids.map(id=>{const a=m.actions[id]||{status:"pending"};return todoLink(m.id,id,`${actionChip(a.status)}<code>${esc(id)}</code>`,"replay-cell"+(histUI.todo===id?" picked":"")).replace('title="',`title="${esc(a.status+(a.error?" · "+a.error:""))} · `)}).join("");
      return `<div class="replay-mission"><strong>${routeLink(["mission",m.id],esc(m.id),"muted-link")}</strong><span class="muted">mission rev ${m.revision}</span><div class="replay-grid">${cells}</div></div>`;
    }).join("")||empty("Nothing had happened at this revision.");
  }
  const diff=rev2?histDiffPanel(mission,rev,rev2,entries):"";
  // Filters: kinds and entities, applied to the journal rows.
  const kindCount={};entries.forEach(e=>kindCount[e.kind]=(kindCount[e.kind]||0)+1);
  const pass=e=>(!histUI.kinds.size||histUI.kinds.has(e.kind))&&(!histUI.todo||e.action===histUI.todo)&&(!histUI.session||e.session===histUI.session)&&(!histUI.worker||e.worker===histUI.worker);
  const kinds=`<div class="chips"><span class="field-label">Kinds</span>${Object.keys(kindCount).sort().map(k=>`<button type="button" class="facet${histUI.kinds.has(k)?" on":""}" data-hist-kind="${esc(k)}" aria-pressed="${histUI.kinds.has(k)}">${esc(k)} <b>${kindCount[k]}</b></button>`).join("")}${histUI.kinds.size?`<button type="button" class="facet clear" data-hist-kind="">all kinds</button>`:""}</div>`;
  const ent=[["mission",mission,"mission"],["todo",histUI.todo,"todo"],["session",histUI.session,"session"],["worker",histUI.worker,"worker"]].filter(x=>x[1]);
  const chips=`<div class="chips"><span class="field-label">Timeline of</span>${ent.length?ent.map(([k,v,ic])=>k==="mission"?routeLink(["history","all",parts[2]],`${icon(ic,12)}${k}: ${esc(v)} <span aria-hidden="true">x</span>`,"facet on","title=\"Remove this filter\""):`<button type="button" class="facet on" data-hist-filter="${k}" data-value="" title="Remove this filter">${icon(ic,12)}${k}: ${esc(v.length>18?v.slice(0,16)+"..":v)} <span aria-hidden="true">x</span></button>`).join(""):`<span class="muted">everything. Use the funnel buttons in the rows to follow one mission, todo, session or worker.</span>`}</div>`;
  const fbtn=(k,v)=>v?`<button type="button" class="funnel" data-hist-filter="${k}" data-value="${esc(v)}" title="Show only this ${k}" aria-label="Show only this ${k}">${icon("search",11)}</button>`:"";
  const shown=entries.filter(pass);
  const rows=shown.slice().reverse().slice(0,400).map(e=>{
    const link=hash("history",M,String(e.rev));
    return `<tr class="kb-row ${e.rev>rev?"future":e.rev===rev?"current":""}${rev2&&e.rev===rev2?" current2":""}"><td class="nowrap"><a href="${esc(link)}" class="mono-link"><code>${e.rev}</code></a>${copyLinkButton(link)}<a href="${esc(hash("history",M,String(Math.min(rev,e.rev)),String(Math.max(rev,e.rev))))}" class="funnel" title="Compare revision ${rev} with ${e.rev}" aria-label="Compare with revision ${e.rev}">${icon("diff",11)}</a></td><td><time>${esc(stamp(e.at))}</time></td><td><code>${esc(e.kind)}</code></td><td>${routeLink(["history",e.mission],esc(e.mission),"muted-link")}${e.action?` / ${todoLink(e.mission,e.action)}${fbtn("todo",e.action)}`:""}</td><td>${e.from?`${esc(e.from)} → `:""}<b>${esc(e.to||e.outcome||"")}</b>${e.run_key?" "+runPageLink(e,"Attempt "+(e.attempt||"detail")):e.attempt?` <span class="muted">attempt ${e.attempt}</span>`:""}</td><td class="nowrap">${e.session?sessionLinkTo(e.session)+fbtn("session",e.session):""}${e.worker?" "+workerLinkTo(e.worker)+fbtn("worker",e.worker):""}</td><td class="wrap">${esc(e.error||e.result||"")}</td></tr>`;
  }).join("");
  return head+filter+`<section class="panel">${panelHead("clock","Replay at revision "+rev)}${scrub}<div class="replay">${replay}</div></section>${diff}<section class="panel">${panelHead("list","Journal",`<span class="count-pill">${shown.length}${shown.length!==entries.length?" of "+entries.length:""}</span>`)}<div class="filter-bar">${chips}${kinds}</div><div class="table-wrap"><table class="journal"><thead><tr><th>Rev</th><th>Time</th><th>Kind</th><th>Mission / todo</th><th>Change</th><th>Session / worker</th><th>Detail</th></tr></thead><tbody>${rows||`<tr><td colspan="7">${empty("No entry.")}</td></tr>`}</tbody></table></div></section>`;
}
function histDiffPanel(mission,rev,rev2,entries){
  const H=insight.hist,a=H.state,b=H.state2,M=mission||"all";
  const tools=`<span class="panel-links">${routeLink(["history",M,String(rev2),String(rev)],"Swap","text-link")}${routeLink(["history",M,String(rev)],"Close","text-link")}</span>`;
  const title=`Changes from revision ${rev} to ${rev2}`;
  if(!a||!b||H.key2!==`${rev2}`)return `<section class="panel">${panelHead("diff",title,tools)}${loading("the second revision")}</section>`;
  const rows=[];
  const ids=new Set([...Object.keys(a.missions),...Object.keys(b.missions)].filter(id=>!mission||id===mission));
  for(const id of [...ids].sort()){
    const A=a.missions[id]?.actions||{},B=b.missions[id]?.actions||{};
    for(const act of [...new Set([...Object.keys(A),...Object.keys(B)])].sort()){
      const x=A[act]?.status||"absent",y=B[act]?.status||"absent";
      if(x!==y)rows.push(`<tr class="kb-row"><td>${routeLink(["mission",id],esc(id),"muted-link")}</td><td>${todoLink(id,act)}</td><td>${actionChip(x)}</td><td>→</td><td>${actionChip(y)}</td><td class="wrap">${esc(B[act]?.error||B[act]?.result||"")}</td></tr>`);
    }
  }
  const lo=Math.min(rev,rev2),hi=Math.max(rev,rev2),between=entries.filter(e=>e.rev>lo&&e.rev<=hi).length;
  return `<section class="panel">${panelHead("diff",title,tools)}<p class="panel-note">${count(rows.length,"action")} changed status; ${count(between,"journal entry","journal entries")} lie between the two revisions.</p>${rows.length?`<div class="table-wrap"><table><thead><tr><th>Mission</th><th>Todo</th><th>At ${rev}</th><th></th><th>At ${rev2}</th><th>Detail</th></tr></thead><tbody>${rows.join("")}</tbody></table></div>`:empty("No action changed status.")}</section>`;
}
function histStart(){
  clearInterval(histUI.play);
  const p=readRoute(),h=insight.data.history;
  if(h&&(Number(p[2])||h.head)>=h.head)goQuiet(hash("history",p[1]||"all",String(h.entries[0]?.rev||1),p[3]));
  histUI.play=setInterval(histTick,1000/histUI.speed);
}
function histStop(){clearInterval(histUI.play);histUI.play=0}
function histTick(){
  const p=readRoute(),h=insight.data.history;
  if(p[0]!=="history"||!h){histStop();return}
  const rev=Number(p[2])||h.head;
  if(rev>=h.head){histStop();render();return}
  goQuiet(hash("history",p[1]||"all",String(rev+1),p[3]));
}
let scrubTimer=0;
document.addEventListener("input",event=>{
  const t=event.target;
  if(t.id==="rev-scrub")document.getElementById("rev-out").textContent=t.value;
  if(t.id==="mem-scrub")document.getElementById("mem-rev-out").textContent=t.value;
  if(t.id==="mem-q"){memUI.q=t.value;render()}
  const f=t.dataset?.logFilter;
  if(f){insight.log[f]=t.value;clearTimeout(scrubTimer);scrubTimer=setTimeout(refreshInsight,250);}
});
// Sliders navigate when released, so a re-render never steals a drag.
document.addEventListener("change",event=>{
  const t=event.target;
  if(t.id==="rev-scrub")location.hash=hash("history",t.dataset.mission,t.value,t.dataset.rev2||undefined);
  if(t.id==="mem-scrub"){try{location.hash=hash(...JSON.parse(t.dataset.route),t.value)}catch{}}
  if(t.id==="hist-speed"){histUI.speed=Number(t.value)||1;if(histUI.play){clearInterval(histUI.play);histUI.play=setInterval(histTick,1000/histUI.speed)}}
});

// ---------------------------------------------------------------- Log
const logUI={facet:{level:"",source:"",mission:""},range:0};
const logFields=["level","mission","session","source","q"];
// applyLogHash copies #/log/<field>/<value> into the filters, once per hash.
function applyLogHash(parts){
  const L=insight.log;
  if(L.hashApplied===location.hash)return;
  L.hashApplied=location.hash;
  if(!logFields.includes(parts[1]))return;
  if(parts[1]==="source")logUI.facet.source=parts[2]||"";
  else L[parts[1]]=parts[2]||"";
}
async function refreshLog(){
  const L=insight.log;
  applyLogHash(readRoute());
  const key=[L.level,L.mission,L.session,L.q].join("|");
  if(key!==L.key){L.key=key;L.entries=[];L.last=0;}
  if(!L.follow&&L.entries.length)return;
  const q={after:String(L.last),limit:"500"};
  for(const k of ["level","mission","session","q"])if(L[k])q[k]=L[k];
  const b=await getJSON("/console/v1/logs?"+new URLSearchParams(q));
  L.entries=L.entries.concat(b.entries||[]).slice(-1000);L.last=b.last;L.capacity=b.capacity;
}
function logLine(e,target){
  const where=[e.mission?routeLink(["mission",e.mission],esc(e.mission),"muted-link"):"",e.action?(e.mission?todoLink(e.mission,e.action,esc(e.action),"muted-link"):esc(e.action)):""].filter(Boolean).join("/");
  return `<div id="log-${e.seq}" class="log-line kb-row ${esc(e.level)}${target?" target":""}"><a class="log-perm" href="${esc(hash("log","line",String(e.seq)))}" title="Permalink to line ${e.seq}">#</a><time title="${esc(e.at)}">${esc(stamp(e.at))}</time><span class="lvl">${esc(e.level)}</span><span class="src">${esc(e.source)}</span><span class="where">${where}</span><span class="msg">${esc(e.message)}${e.session?" "+sessionLinkTo(e.session):""}</span></div>`;
}
function logView(parts){
  const L=insight.log;
  applyLogHash(parts);
  const head=hero("Log","swarmd, driver and console lines, kept in a bounded in-memory ring.")+"<!--error-->";
  const opt=(v,label,cur)=>`<option value="${esc(v)}"${v===cur?" selected":""}>${esc(label)}</option>`;
  const bar=`<div class="log-bar"><div class="select-wrap"><select data-log-filter="level" aria-label="Level">${opt("","All levels",L.level)}${["info","warn","error"].map(l=>opt(l,l+" and above",L.level)).join("")}</select></div><div class="select-wrap"><select data-log-filter="mission" aria-label="Mission">${opt("","All missions",L.mission)}${[...model.missions.keys()].map(m=>opt(m,m,L.mission)).join("")}</select></div><input id="log-session" data-log-filter="session" placeholder="Session" value="${esc(L.session)}" aria-label="Session"><input id="log-q" data-log-filter="q" data-search type="search" placeholder="Search text" value="${esc(L.q)}" aria-label="Text"><button type="button" class="secondary small" data-follow aria-pressed="${L.follow}">${icon(L.follow?"pause":"play",13)}${L.follow?"Following":"Paused"}</button><span class="muted">${L.entries.length} lines · ring of ${L.capacity??"?"}</span></div>`;
  // Client-side: the time range and the exact-match facets.
  const now=Date.now()+insight.skew,inRange=e=>!logUI.range||now-Date.parse(e.at)<=logUI.range*60000;
  const F=logUI.facet,passFacet=(e,skip)=>Object.keys(F).every(k=>k===skip||!F[k]||e[k]===F[k]);
  const base=L.entries.filter(inRange);
  const facet=k=>{const c={};base.filter(e=>passFacet(e,k)).forEach(e=>{const v=e[k]||"";if(v)c[v]=(c[v]||0)+1});
    const keys=Object.keys(c).sort();
    return `<div class="chips"><span class="field-label">${k}</span>${keys.length?keys.map(v=>`<button type="button" class="facet${k==="level"?" lv-"+esc(v):""}${F[k]===v?" on":""}" data-log-facet="${k}" data-value="${esc(F[k]===v?"":v)}" aria-pressed="${F[k]===v}">${esc(v)} <b>${c[v]}</b></button>`).join(""):`<span class="muted">none</span>`}</div>`};
  const ranges=`<div class="chips"><span class="field-label">Time</span>${[[5,"Last 5 m"],[15,"Last 15 m"],[60,"Last 1 h"],[0,"All"]].map(([v,l])=>`<button type="button" class="facet${logUI.range===v?" on":""}" data-log-range="${v}" aria-pressed="${logUI.range===v}">${l}</button>`).join("")}</div>`;
  const shown=base.filter(e=>passFacet(e,""));
  const target=parts[1]==="line"?Number(parts[2]):0;
  const missing=target&&L.entries.length&&!L.entries.some(e=>e.seq===target)?`<p class="notice">${icon("question",16)} Line ${target} is not among the ${L.entries.length} lines held; the ring keeps only the most recent ones, or a filter hides it.</p>`:"";
  const rows=shown.map(e=>logLine(e,e.seq===target)).join("");
  return head+missing+`<section class="panel">${bar}<div class="filter-bar">${ranges}${facet("level")}${facet("source")}${facet("mission")}</div><div class="log-head muted">${shown.length} of ${L.entries.length} lines shown${target?` · ${routeLink(["log"],"clear the permalink","text-link")}`:""}</div><div class="log-box" id="log-box" data-keep-scroll>${rows||empty("No line matches.")}</div></section>`;
}
document.addEventListener("click",event=>{
  const t=event.target.closest("button");
  if(!t)return;
  if(t.matches("[data-follow]")){insight.log.follow=!insight.log.follow;render();refreshInsight();}
  if(t.dataset.logFacet){logUI.facet[t.dataset.logFacet]=t.dataset.value;render()}
  if(t.dataset.logRange!==undefined){logUI.range=Number(t.dataset.logRange);render()}
  if(t.dataset.histKind!==undefined){const k=t.dataset.histKind;if(!k)histUI.kinds.clear();else histUI.kinds.has(k)?histUI.kinds.delete(k):histUI.kinds.add(k);render()}
  if(t.dataset.histFilter){histUI[t.dataset.histFilter]=t.dataset.value;render()}
  if(t.matches("[data-hist-play]")){histUI.play?histStop():histStart();render()}
  if(t.matches("[data-mem-play]")){memUI.play?memStop():memStart();render()}
  if(t.dataset.memToggle){const k=t.dataset.memToggle;memUI.collapsed.has(k)?memUI.collapsed.delete(k):memUI.collapsed.add(k);render()}
  if(t.dataset.memAll==="open"){memUI.collapsed.clear();render()}
  if(t.dataset.memAll==="close"){const v=(insight.data.mem||[]).find(x=>x.mission===t.dataset.mission);memTodoWalk(v?.todos,x=>{if((x.todos||[]).length)memUI.collapsed.add(t.dataset.mission+" :: "+x.id)});render()}
  if(t.matches("[data-doctor-download]"))doctorDownload();
});
// A link may carry data-hist-todo (or -session, -worker) to open History on that entity.
document.addEventListener("click",event=>{
  const a=event.target.closest("a[data-hist-todo],a[data-hist-session],a[data-hist-worker]");
  if(!a)return;
  histUI.todo=a.dataset.histTodo||"";histUI.session=a.dataset.histSession||"";histUI.worker=a.dataset.histWorker||"";
});
window.addEventListener("hashchange",()=>{
  const s=readRoute()[0];
  if(s!=="history")histStop();
  if(s!=="mem")memStop();
});

// ---------------------------------------------------------------- Doctor
async function loadDoctor(){
  insight.data.doctor=await getJSON("/console/v1/doctor");
  try{insight.aux.doctor=await getJSON("/console/v1/doctor/history")}catch{insight.aux.doctor=null}
}
function doctorStrip(runs,id){
  const cells=runs.slice(-48).map(r=>{const s=r.checks?.[id]||"none";return `<i class="cell ${esc(s)}" title="${esc(stamp(r.at))}: ${esc(s)}"></i>`}).join("");
  return cells?`<span class="strip" aria-label="Last ${Math.min(48,runs.length)} runs">${cells}</span>`:"";
}
function doctorTrend(runs,c){
  for(let i=runs.length-1;i>=0;i--){
    const s=runs[i].checks?.[c.id];
    if(s&&s!==c.status)return `<span class="trend ${esc(s)}">was ${esc(s)} ${esc(agoText(runs[i].at))}</span>`;
  }
  const seen=runs.filter(r=>r.checks?.[c.id]).length;
  return seen?`<span class="trend">${esc(c.status)} in all ${seen} runs since ${esc(stamp(runs.find(r=>r.checks?.[c.id]).at))}</span>`:"";
}
function doctorView(){
  const d=insight.data.doctor,runs=insight.aux.doctor?.runs||[];
  const head=hero("Doctor","One line per check, grouped by area. Each line that is not green names its exact fix.",d?`<span class="doctor-badge ${esc(d.status)}">${esc(d.status)}</span>`:"")+"<!--error-->";
  if(!d)return head+loading("the checks");
  const n={green:0,amber:0,red:0};d.checks.forEach(c=>n[c.status]=(n[c.status]||0)+1);
  const tiles=`<div class="stats">${[["red","Red","drop"],["amber","Amber","wait"],["green","Green","check"]].map(([k,l,ic])=>`<div class="stat doc-${k}"><span class="stat-icon">${icon(ic,19)}</span><div><strong>${n[k]}</strong><span>${l} checks</span></div></div>`).join("")}</div>`;
  const areas=new Map();
  const order={red:0,amber:1,green:2};
  for(const c of d.checks){const a=c.area||"general";if(!areas.has(a))areas.set(a,[]);areas.get(a).push(c)}
  const worst=list=>list.reduce((w,c)=>order[c.status]<order[w]?c.status:w,"green");
  const groups=[...areas.entries()].sort((x,y)=>order[worst(x[1])]-order[worst(y[1])]||x[0].localeCompare(y[0])).map(([area,list])=>`<section class="panel">${panelHead("pulse",area,`<span class="dot ${esc(worst(list))}" title="${esc(worst(list))}"></span>`)}<ul class="checks">${list.sort((x,y)=>order[x.status]-order[y.status]).map(c=>{
    const fixID="fix-"+domId(c.id);
    const fix=c.fix&&c.status!=="green"?`<div class="fix-block"><div class="out-head"><span class="field-label">${icon("prompt",13)} Fix</span>${copyButton(fixID)}</div><pre id="${fixID}" class="fix-code">${esc(c.fix)}</pre></div>`:c.fix?`<p class="fix muted">Fix if it turns: ${esc(c.fix)}</p>`:"";
    return `<li class="check kb-row ${esc(c.status)}" data-check="${esc(c.id)}"><span class="dot ${esc(c.status)}"></span><div><div class="check-top"><strong>${esc(c.title)}</strong>${doctorTrend(runs,c)}</div><p>${esc(c.detail)}</p>${doctorStrip(runs,c.id)}${fix}</div><code>${esc(c.id)}</code></li>`}).join("")}</ul></section>`).join("");
  const tools=`<div class="mission-context"><button type="button" class="secondary small" data-doctor-download>${icon("download",14)}Download JSON</button><a class="text-link" href="/console/v1/doctor">Raw reply</a><a class="text-link" href="/console/v1/doctor/history">Raw history</a><span class="muted">${runs.length?`${runs.length} recorded runs since ${esc(stamp(runs[0].at))}`:"No history recorded yet"}</span></div>`;
  return head+tiles+tools+groups+`<p class="muted">Checked at ${esc(stamp(d.now))} UTC.</p>`;
}
function doctorDownload(){
  const body=JSON.stringify({doctor:insight.data.doctor||null,history:insight.aux.doctor||null,exported_at:new Date().toISOString()},null,2);
  const url=URL.createObjectURL(new Blob([body],{type:"application/json"}));
  const a=document.createElement("a");
  a.href=url;a.download=`swarm-doctor-${new Date().toISOString().replace(/[:.]/g,"-")}.json`;
  document.body.appendChild(a);a.click();a.remove();
  setTimeout(()=>URL.revokeObjectURL(url),4000);
}

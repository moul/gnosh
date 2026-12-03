// Canonical graph links are also the join keys. An action containing "/" stays
// one encoded segment, and two missions may use the same local action ID.
const programmeHref=()=>hash("graph");
const roadmapHref=id=>hash("graph","@roadmap",id);
const missionHref=m=>hash("graph",m);
const projectNodeHref=id=>hash("graph","@project",id);
const frameHref=(m,f)=>hash("graph",m,f);
const runHref=(m,f,n)=>hash("graph",m,f,"attempt",String(n));
const evidenceHref=(m,f,id)=>hash("graph",m,f,"event",id);
const typeIcon={Programme:"graph",Roadmap:"roadmap",Goal:"goal",Mission:"mission",Todo:"todo",Attempt:"session",Observation:"eye",Decision:"question",Note:"mem",Gate:"question","Human action":"sessions"};
const stateLabel={...states,active:"Running",open:"Queued",waiting:"Needs input"};
function nodeStateLabel(n){
  const labels=["Programme","Roadmap","Goal","Note"].includes(n.type)?states:stateLabel;
  return labels[n.state]||states.unknown;
}
const workChip=n=>`<span class="work-chip sw-${esc(n.state)}"><i></i>${esc(nodeStateLabel(n))}</span>`;
const outlineLink=(href,label)=>`<a class="outline-link" href="${esc(href)}">${esc(label)} ${icon("chevron",13)}</a>`;
const groupState=nodes=>["active","waiting","failed","blocked","open","done","dropped"].find(s=>nodes.some(n=>n.state===s))||"unknown";
const eventKind={"run.started":"Attempt started","run.ended":"Attempt finished","run.log":"Run update","plan.add":"Todo added","plan.drop":"Todo dropped","frame.state":"State changed",observation:"Observation",decision:"Human checkpoint","decision.resolved":"Checkpoint cleared",result:"Result recorded","action.status":"State changed","action.error":"Driver error","mission.created":"Mission created","mission.imported":"Mission imported","mission.planning":"Plan updated"};
let cachedWork;
function workIndex(){
  const attempts=insight.data.attempts,parts=readRoute(),detail=insight.aux.graph;
  const focus=parts[0]==="graph"&&detail&&detail.mission===parts[1]&&detail.frame===parts[2]?detail:null;
  if(cachedWork?.model===model&&cachedWork.cursor===model.cursor&&cachedWork.attempts===attempts&&cachedWork.focus===focus&&cachedWork.projectGraph===projectGraph)return cachedWork;
  const nodes=new Map(),edges=[],incoming=new Map(),outgoing=new Map();
  function add(type,href,id,title,state,extra={}){
    const node={type,href,id,title:title||id,state:state||"unknown",...extra};
    nodes.set(href,node);return node;
  }
  function edge(from,to,kind){
    if(from===to||!nodes.has(from)||!nodes.has(to))return;
    const e={from,to,kind};edges.push(e);
    if(!incoming.has(to))incoming.set(to,[]);
    if(!outgoing.has(from))outgoing.set(from,[]);
    incoming.get(to).push(e);outgoing.get(from).push(e);
  }
  const projectItems=(projectGraph?.nodes||[]).filter(n=>n.kind==="goal"||n.kind==="note");
  const roadmapGoals=entries(model.objectives).filter(o=>!o.synthetic||!projectItems.length).map(o=>add("Goal",roadmapHref(o.id),o.id,o.title,objectiveState(o),{raw:o}));
  const projectNodes=projectItems.map(n=>add(n.kind==="goal"?"Goal":"Note",projectNodeHref(n.id),n.id,n.title,n.state==="todo"?"open":n.state,{
    raw:n,why:n.why,caused_by:n.caused_by,owner:n.author,score:n.scores?.at(-1)
  }));
  const goals=[...roadmapGoals,...projectNodes.filter(n=>n.type==="Goal")];
  const roadmap=add("Roadmap",roadmapHref(),model.roadmap.id||"roadmap",model.roadmap.title,groupState(goals),{why:model.roadmap.description});
  const programme=add("Programme",programmeHref(),"programme","Swarm programme",roadmap.state);
  edge(programme.href,roadmap.href,"contains");
  const byMission=new Map();
  const global=attempts?.attempts||[];
  const loaded=focus?global.filter(a=>a.mission!==focus.mission||a.action!==focus.frame).concat(focus.attempts):global;
  for(const a of loaded){
    if(!byMission.has(a.mission))byMission.set(a.mission,[]);
    byMission.get(a.mission).push(a);
  }
  const latestAt=Date.parse(model.events.at(-1)?.at);
  for(const m of model.missions.values()){
    const mn=add("Mission",missionHref(m.id),m.id,m.title,missionState(m),{m,why:m.why||m.brief,caused_by:m.caused_by});
    const humanFrames=new Set(entries(m.decisions).map(d=>d.frame));
    for(const f of m.frames.values()){
      const type=({gate:"Gate",human:"Human action"})[f.action_kind]||"Todo";
      const owner=type!=="Todo"||f.action_kind==="input"||humanFrames.has(f.id)?"Operator":f.worker;
      const title=type==="Gate"?gateTitle(f.prompt,f.id,m,m.id):f.title;
      add(type,frameHref(m.id,f.id),f.id,title,f.state,{m,f,owner,why:f.why||f.reason||f.prompt,caused_by:f.caused_by});
    }
    const records=byMission.get(m.id)||[],known=new Set(records.map(a=>a.run_key));
    const ends=new Map(m.events.filter(e=>e.kind==="run.ended").map(e=>[e.id,e]));
    const all=[...records];
    for(const r of m.runs.values()){
      if(known.has(r.id))continue;
      const end=ends.get(r.id),start=Date.parse(r.at);
      const until=end?Date.parse(end.at):model.source==="daemon"?Date.now()+insight.skew:latestAt;
      all.push({action:r.frame,run_key:r.id,session:r.session,worker:r.worker,n:r.attempt,
        duration_seconds:Number.isFinite(start)&&Number.isFinite(until)?Math.max(0,(until-start)/1000):undefined,
        outcome:r.state==="active"?"running":r.state==="done"?"succeeded":r.state,started_at:r.at,ended_at:end?.at,
        output:end?.text?{text:end.text}:null});
    }
    const spans=[],owners=new Set();
    for(const a of all){
      const f=nodes.get(frameHref(m.id,a.action));
      if(!f)continue;
      const n=a.n||((f.attemptCount||0)+1),state=outcomeLook[a.outcome]?.[0]||a.outcome;
      const node=add("Attempt",runHref(m.id,a.action,n),a.run_key,`Attempt ${n}`,state,
        {m,f:f.f,a,owner:a.worker||a.session,duration:a.duration_seconds,caused_by:a.caused_by,why:a.why||a.error||f.why||m.runs.get(a.run_key)?.prompt});
      f.attemptCount=(f.attemptCount||0)+1;
      if(Number.isFinite(node.duration))f.duration=(f.duration||0)+node.duration;
      if(node.owner){f.owner=node.owner;owners.add(node.owner)}
      const start=Date.parse(a.started_at);
      if(Number.isFinite(start)&&Number.isFinite(node.duration))spans.push([start,start+node.duration*1000]);
      edge(f.href,node.href,"attempt");
    }
    if(spans.length)mn.duration=(Math.max(...spans.map(s=>s[1]))-Math.min(...spans.map(s=>s[0])))/1000;
    if(owners.size)mn.owner=[...owners].join(", ");
    const witnesses=new Map();
    for(const e of [...m.observations.values(),...m.decisions.values()]){
      const decision=e.kind==="decision";
      if(decision&&["gate","human"].includes(m.frames.get(e.frame)?.action_kind))continue;
      const en=add(decision?"Decision":"Observation",evidenceHref(m.id,e.frame,e.id),e.id,e.title,decision?"waiting":"done",
        {m,f:m.frames.get(e.frame),owner:decision?"Operator":undefined,why:e.detail,raw:e});
      witnesses.set(e.id,en);
      edge(frameHref(m.id,e.frame),en.href,decision?"checkpoint":"observed");
    }
    for(const f of m.frames.values()){
      const node=nodes.get(frameHref(m.id,f.id));
      edge(f.parent?frameHref(m.id,f.parent):mn.href,node.href,"contains");
      for(const d of f.depends||[])edge(frameHref(m.id,d),node.href,"depends");
    }
    for(const e of [...m.changes,...m.decisions.values()]){
      const node=e.kind==="decision"?witnesses.get(e.id):nodes.get(frameHref(m.id,e.id));
      if(!node)continue;
      if(e.reason)node.why=e.reason;
      if(witnesses.has(e.cause))edge(witnesses.get(e.cause).href,node.href,"cause");
    }
    for(const result of m.results.values()){
      const f=nodes.get(frameHref(m.id,result.frame));
      if(f)(f.results??=[]).push(result);
    }
  }
  const projectHrefs=new Map(projectNodes.map(n=>[n.id,n.href]));
  const projectHref=id=>projectHrefs.get(id)||missionHref(id);
  const members=new Map(roadmapGoals.map(g=>[g.href,new Set(g.raw.missions||[])]));
  for(const g of projectNodes){
    if(g.type==="Goal")members.set(g.href,new Set((g.raw.requires||[]).map(r=>r.mission)));
  }
  for(const m of model.missions.values()){
    const [kind,project,id]=(m.caused_by?.node||"").split("/");
    if(kind==="goal"&&project===PROJECT)members.get(projectNodeHref(id))?.add(m.id);
  }
  for(const e of projectGraph?.edges||[]){
    if(e.removed_rev)continue;
    const goal=members.get(projectHref(e.from));
    if(goal&&model.missions.has(e.to))goal.add(e.to);
    else edge(projectHref(e.to),projectHref(e.from),"depends");
  }
  for(const g of goals){
    edge(roadmap.href,g.href,"contains");
    for(const id of members.get(g.href))edge(g.href,missionHref(id),"contains");
    g.missionCount=(outgoing.get(g.href)||[]).filter(e=>e.kind==="contains").length;
    if(!roadmapGoals.includes(g))continue;
    for(const id of g.raw.requires||[]){
      edge(roadmapHref(id),g.href,"depends");
      const parent=model.objectives.get(id);
      for(const a of parent?.missions||[])for(const b of g.raw.missions||[])edge(missionHref(a),missionHref(b),"depends");
    }
  }
  for(const m of model.missions.values()){
    const href=missionHref(m.id);
    if(!(incoming.get(href)||[]).some(e=>e.kind==="contains"))edge(roadmap.href,href,"contains");
  }
  cachedWork={model,projectGraph,projectNodes,roadmapGoals,cursor:model.cursor,attempts,focus,nodes,edges,incoming,outgoing,goals,roadmap,programme};
  return cachedWork;
}
function originLabel(cause){
  return `Caused by ${cause.node} · rev ${cause.event}`;
}
function originLink(cause,current){
  if(!cause)return "";
  const link=String(cause.event)===current?esc(originLabel(cause)):outlineLink(hash("timeline",String(cause.event)),originLabel(cause));
  const run=cause.node.startsWith("attempt/")?outlineLink(hash("run",cause.node.slice(8)),"Open run"):"";
  return `<div class="origin-link">${link}${run}</div>`;
}
function eventFacts(e){
  const w=workIndex(),m=model.missions.get(e.mission);
  const f=e.action||e.frame||(m?.frames.has(e.id)?e.id:"");
  let href=f?frameHref(e.mission,f):m?missionHref(m.id):w.roadmap.href;
  if(e.node)href=w.nodes.has(projectNodeHref(e.node))?projectNodeHref(e.node):w.nodes.has(missionHref(e.node))?missionHref(e.node):href;
  if(e.kind==="objective")href=roadmapHref(e.id);
  if(["observation","decision"].includes(e.kind)&&w.nodes.has(evidenceHref(e.mission,f,e.id)))href=evidenceHref(e.mission,f,e.id);
  if(e.attempt&&w.nodes.has(runHref(e.mission,f,e.attempt)))href=runHref(e.mission,f,e.attempt);
  const node=w.nodes.get(href),cause=m?.observations.get(e.cause);
  const title=e.text||e.title||(e.kind==="human.waiting"?e.result:null)||
    (e.kind==="edge.added"?`${node?.title||e.node} requires ${w.nodes.get(projectNodeHref(e.target))?.title||e.target}`:null)||(e.kind==="goal.score"?`${node?.title||e.node} scored ${e.value}`:null)||
    (e.control?`${e.control.mission||e.control.project||"Swarm"} · ${e.control.mode}`:null)||(e.to&&f?`${f} → ${e.to}`:node?.title)||e.id||e.kind;
  const run=m?.runs.get(e.run||e.run_key||e.id);
  const frame=m?.frames.get(f);
  let dispatchReason="";
  if(e.to==="starting")dispatchReason=frame?.depends?.length?"Prerequisites satisfied: "+frame.depends.join(", "):"Ready for dispatch"+(e.worker?" on "+e.worker:"")+".";
  else if(e.to==="running"&&e.session)dispatchReason="Session "+e.session+" started"+(e.worker?" on "+e.worker:"")+".";
  else if(e.next_attempt_at)dispatchReason="Retry scheduled for "+stamp(e.next_attempt_at)+" UTC.";
  else if(e.to==="succeeded"&&frame?.action_kind==="input")dispatchReason="Operator input received.";
  const why=e.why||e.reason||e.error||e.result||cause?.title||e.detail||dispatchReason||
    (e.from&&e.to?`${e.worker?e.worker+" · ":""}${e.from} → ${e.to}${e.outcome?" · "+e.outcome:""}`:null)||
    (e.kind==="mission.created"?`${count(e.actions?.length||0,"todo")} submitted to the scheduler.`:null)||
    (e.kind==="run.log"?m?.brief:"")||run?.prompt||node?.why||"No reason recorded.";
  return {run:e.run_key||run?.id||(e.caused_by?.node.startsWith("attempt/")?e.caused_by.node.slice(8):""),key:String(e.rev||e.seq),at:e.at,kind:eventKind[e.kind]||e.kind,title,why,cause:e.caused_by,href,mission:e.mission};
}
function workEvents(){
  return model.source==="daemon"?mxJournal.entries:model.events;
}

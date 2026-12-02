const sectionNames={mem:"Memory",run:"Prompt and run",obs:"Observations",results:"Results"};
function actionDetails(m,frame) {
  if(!frame)return empty("The source publishes no mem frame.");
  const holds=entries(m.runs).filter(r=>r.frame===frame.id&&r.state==="active");
  const observations=entries(m.observations).filter(e=>e.frame===frame.id);
  const changes=m.changes.filter(e=>e.id===frame.id);
  const results=entries(m.results).filter(e=>e.frame===frame.id);
  return `<div class="kicker">${icon("tree",15)}Selected frame</div><div class="frame-title"><h3>${esc(frame.title)}</h3>${stateChip(frame.state)}</div><code class="path">${esc(frame.path||frame.id)}</code>
    ${holds.length?`<div class="hold">${icon("sessions",16)}<span>Held by</span>${holds.map(r=>routeLink(missionRoute(m,"run",frame.id,r.id),esc(r.session||r.id),"text-link")).join(", ")}</div>`:""}
    ${frame.depends?.length?`<div class="field-label">Prerequisite actions</div><div>${frame.depends.map(k=>routeLink(missionRoute(m,"mem",k),esc(m.frames.get(k)?.title||k),"dep-link")).join(" ")}</div>`:""}
    ${changes.map(e=>`<div class="trace-note"><strong>${e.kind==="plan.add"?"Why this action was added":"Why this action was dropped"}</strong><p>${esc(e.reason)}</p>${causeLink(m,e)}</div>`).join("")}
    ${observations.map(e=>routeLink(missionRoute(m,"obs",frame.id,e.id),icon("eye",15)+`<span>${esc(e.title)}</span>`,"detail-link")).join("")}
    ${results.map(e=>routeLink(missionRoute(m,"results",frame.id,e.id),icon("evidence",15)+`<span>${esc(e.title)}</span>`,"detail-link")).join("")}
    ${todoLink(m.id,frame.id,icon("todo",15)+"<span>Execution detail: attempts, retries and output</span>","detail-link")}
    ${holds.filter(r=>r.session).map(r=>sessionLinkTo(r.session,icon("session",15)+`<span>Session ${esc(r.session.slice(0,16))}</span>`,"detail-link")).join("")}`;
}
function causeLink(m,e){
  if(!e.cause)return "";
  const cause=m.observations.get(e.cause);
  return cause?routeLink(missionRoute(m,"obs",cause.frame,cause.id),icon("eye",14)+`${esc(cause.id)} · ${esc(cause.title)}`,"cause-link"):metaId(e.cause);
}
function memTree(m,selected){
  const frames=entries(m.frames), children=new Map();
  frames.forEach(f=>{let k=f.parent&&m.frames.has(f.parent)?f.parent:"";if(!children.has(k))children.set(k,[]);children.get(k).push(f)});
  const visited=new Set();
  function branch(f,depth){
    if(visited.has(f.id))return "";
    visited.add(f.id);
    return routeLink(missionRoute(m,"mem",f.id),`<span class="tree-line"></span><span class="tree-symbol ${esc(Object.hasOwn(states,f.state)?f.state:"unknown")}">${icon(statusIcon[f.state]||"open",15)}</span><span class="tree-label"><strong>${esc(f.title)}</strong><small>${esc(f.path||f.id)}</small></span>`,
      "tree-row"+(selected?.id===f.id?" chosen":""),`data-frame="${esc(f.id)}" ${selected?.id===f.id?'aria-current="true"':""} style="--depth:${Math.min(depth,5)}"`) + (children.get(f.id)||[]).map(child=>branch(child,depth+1)).join("");
  }
  return (children.get("")||[]).map(f=>branch(f,0)).join("")+frames.filter(f=>!visited.has(f.id)).map(f=>branch(f,0)).join("");
}
function changesView(m){
  if(!m.changes.length)return empty("No plan change reason published.");
  return `<div class="changes">${m.changes.slice().reverse().map(e=>`<article class="change"><span class="change-mark ${e.kind==="plan.add"?"add":"remove"}">${icon(e.kind==="plan.add"?"plus":"minus",16)}</span><div><div class="change-label">${e.kind==="plan.add"?"Action added":"Action dropped"} <code>${stamp(e.at)}</code></div><h3>${routeLink(missionRoute(m,"mem",e.id),esc(m.frames.get(e.id)?.title||e.id),"muted-link")}</h3><p>${esc(e.reason)}</p>${causeLink(m,e)}</div></article>`).join("")}</div>`;
}
function eventText(m,e){
  const f=m.frames.get(e.frame || e.id);
  return e.text || e.title || (e.kind==="plan.drop"?`Action dropped · ${f?.title||e.id}`:e.kind==="run.started"?"Session started":e.kind==="run.ended"?"Session ended":e.id);
}
function runView(m,chosenFrame,evidence){
  const runs=entries(m.runs);
  const run=m.runs.get(evidence)||runs.find(r=>r.frame===chosenFrame?.id)||runs.find(r=>r.state==="active")||runs[0];
  if(!run)return `<section class="panel">${panelHead("sessions","Run")}${empty("No run attached to this mission.")}</section>`;
  const events=m.events.filter(e=>e.run===run.id || (e.id===run.id && e.kind.startsWith("run."))).slice().reverse();
  return `<section class="panel">${panelHead("sessions","Run",stateChip(run.state))}<div class="run-bar"><div><span class="field-label">Session</span><strong>${esc(run.session||"Not published")}</strong></div><div><span class="field-label">Run ID</span>${metaId(run.id)}</div><div><span class="field-label">Mem frame</span>${routeLink(missionRoute(m,"mem",run.frame),esc(m.frames.get(run.frame)?.path || run.frame),"mono-link")}</div></div>${runs.length>1?`<div class="run-choices">${runs.map(r=>routeLink(missionRoute(m,"run",r.frame,r.id),esc(r.id),"dep-link")).join("")}</div>`:""}
    <div class="prompt-box"><div class="kicker">${icon("prompt",15)}Generated prompt</div><p data-prompt>${esc(run.prompt||"The source does not publish the prompt of this run.")}</p></div></section>
    <section class="panel">${panelHead("pulse",model.source==="daemon"?"Run lifecycle":"Run journal",`<span class="muted">${count(events.length,"event")}</span>`)}<ol class="timeline">${events.map(e=>`<li><time>${e.revision ? "rev. "+e.revision : stamp(e.at)}</time><span class="timeline-dot"></span><div><strong>${esc(eventText(m,e))}</strong><small>${esc(e.kind)} · ${esc(e.id)}</small></div></li>`).join("")}</ol></section>`;
}
function evidenceView(m,tab,selected){
  const isObs=tab==="obs";
  const list=entries(isObs?m.observations:m.results).reverse();
  if(selected)list.sort((a,b)=>Number(b.id===selected)-Number(a.id===selected));
  return `<section class="panel">${panelHead(isObs?"eye":"evidence",isObs?"Mission observations":"Mission results",`<span class="count-pill">${list.length}</span>`)}${list.length?`<div class="evidence-list">${list.map(e=>`<article class="evidence ${e.id===selected?"focused":""}" data-evidence="${esc(e.id)}"><div class="evidence-meta">${metaId(e.id)}<time>${e.at?stamp(e.at)+" UTC":""}</time></div><h3>${esc(e.title)}</h3><p>${esc(e.detail)}</p>${e.artifact?`<code class="artifact">${icon("book",14)}${esc(e.artifact)}</code>`:""}<div class="evidence-links">${e.frame?routeLink(missionRoute(m,"mem",e.frame),icon("tree",14)+esc(m.frames.get(e.frame)?.path || e.frame),"cause-link"):""}${e.run?routeLink(missionRoute(m,"run",e.frame,e.run),icon("sessions",14)+esc(e.run),"cause-link"):""}</div></article>`).join("")}</div>`:empty(isObs?"No observation published.":"No result published.")}</section>`;
}
function missionView(parts){
  const m=parts[1]?model.missions.get(parts[1]):model.missions.get(lastMission)||entries(model.missions)[0];
  if(!m)return hero("Mission not found","")+empty("This mission is not in the received feed.");
  lastMission=m.id;
  const tab=Object.hasOwn(sectionNames,parts[2])?parts[2]:"mem";
  const selected=m.frames.get(parts[3])||m.frames.get(entries(m.runs).find(r=>r.state==="active")?.frame)||entries(m.frames)[0];
  const options=entries(model.missions).map(x=>`<option value="${esc(x.id)}" ${x===m?"selected":""}>${esc(x.id)} · ${esc(x.title)}</option>`).join("");
  const goals=entries(model.objectives).filter(o=>(o.missions||[]).includes(m.id));
  const crumbs=`<div class="mission-context">${metaId(m.id)}${goals.map(o=>routeLink(["roadmap",o.id],icon("goal",14)+esc(o.title),"cause-link")).join("")}${stateChip(missionState(m))}<span class="ctx-links">${routeLink(["attempts",m.id],icon("list",14)+"Attempts","text-link")}${routeLink(["graph",m.id],icon("graph",14)+"Graph","text-link")}${routeLink(["mem",m.id],icon("mem",14)+"Mem","text-link")}${routeLink(["history",m.id],icon("history",14)+"History","text-link")}</span></div>`;
  const tabs=`<nav class="tabs" aria-label="Mission sections">${Object.entries(sectionNames).map(([k,label])=>routeLink(missionRoute(m,k,selected?.id),esc(label)+(k==="obs"?`<span>${m.observations.size}</span>`:k==="results"?`<span>${m.results.size}</span>`:""),k===tab?"current":"",k===tab?'aria-current="page"':"")).join("")}</nav>`;
  let body;
  if(tab==="run")body=runView(m,selected,parts[4]);
  else if(tab==="obs"||tab==="results")body=evidenceView(m,tab,parts[4]);
  else body=`<section class="panel">${panelHead("tree","Mem tree",`<span class="muted">${count(m.frames.size,"frame")}</span>`)}<div class="mem-split"><div class="mem-tree">${memTree(m,selected)}</div><aside class="frame-inspector">${actionDetails(m,selected)}</aside></div></section><section class="panel">${panelHead("git","Plan changes",`<span class="count-pill">${m.changes.length}</span>`)}${changesView(m)}</section>`;
  return crumbs+hero(m.title,m.brief || (model.source==="daemon"?"Swarm actions · mem observations and plan reasons are not available through the v1 API.":""),`<div class="select-wrap"><select id="mission-select" aria-label="Choose the mission">${options}</select></div>`)+tabs+body;
}

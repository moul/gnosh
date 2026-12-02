const sectionNames={mem:"Mémoire",run:"Prompt et run",obs:"Observations",results:"Résultats"};
function actionDetails(m,frame) {
  if(!frame)return empty("La source ne publie aucune frame mem.");
  const holds=entries(m.runs).filter(r=>r.frame===frame.id&&r.state==="active");
  const observations=entries(m.observations).filter(e=>e.frame===frame.id);
  const changes=m.changes.filter(e=>e.id===frame.id);
  const results=entries(m.results).filter(e=>e.frame===frame.id);
  return `<div class="kicker">${icon("tree",15)}Frame sélectionnée</div><div class="frame-title"><h3>${esc(frame.title)}</h3>${stateChip(frame.state)}</div><code class="path">${esc(frame.path||frame.id)}</code>
    ${holds.length?`<div class="hold">${icon("sessions",16)}<span>Détenue par</span>${holds.map(r=>routeLink(missionRoute(m,"run",frame.id,r.id),esc(r.session||r.id),"text-link")).join(", ")}</div>`:""}
    ${frame.depends?.length?`<div class="field-label">Actions prérequises</div><div>${frame.depends.map(k=>routeLink(missionRoute(m,"mem",k),esc(m.frames.get(k)?.title||k),"dep-link")).join(" ")}</div>`:""}
    ${changes.map(e=>`<div class="trace-note"><strong>${e.kind==="plan.add"?"Pourquoi cette action a été ajoutée":"Pourquoi cette action a été abandonnée"}</strong><p>${esc(e.reason)}</p>${causeLink(m,e)}</div>`).join("")}
    ${observations.map(e=>routeLink(missionRoute(m,"obs",frame.id,e.id),icon("eye",15)+`<span>${esc(e.title)}</span>`,"detail-link")).join("")}
    ${results.map(e=>routeLink(missionRoute(m,"results",frame.id,e.id),icon("evidence",15)+`<span>${esc(e.title)}</span>`,"detail-link")).join("")}`;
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
  if(!m.changes.length)return empty("Aucun motif de changement de plan publié.");
  return `<div class="changes">${m.changes.slice().reverse().map(e=>`<article class="change"><span class="change-mark ${e.kind==="plan.add"?"add":"remove"}">${icon(e.kind==="plan.add"?"plus":"minus",16)}</span><div><div class="change-label">${e.kind==="plan.add"?"Action ajoutée":"Action abandonnée"} <code>${stamp(e.at)}</code></div><h3>${routeLink(missionRoute(m,"mem",e.id),esc(m.frames.get(e.id)?.title||e.id),"muted-link")}</h3><p>${esc(e.reason)}</p>${causeLink(m,e)}</div></article>`).join("")}</div>`;
}
function eventText(m,e){
  const f=m.frames.get(e.frame || e.id);
  return e.text || e.title || (e.kind==="plan.drop"?`Action abandonnée · ${f?.title||e.id}`:e.kind==="run.started"?"Session démarrée":e.kind==="run.ended"?"Session terminée":e.id);
}
function runView(m,chosenFrame,evidence){
  const runs=entries(m.runs);
  const run=m.runs.get(evidence)||runs.find(r=>r.frame===chosenFrame?.id)||runs.find(r=>r.state==="active")||runs[0];
  if(!run)return `<section class="panel">${panelHead("sessions","Run")}${empty("Aucun run rattaché à cette mission.")}</section>`;
  const events=m.events.filter(e=>e.run===run.id || (e.id===run.id && e.kind.startsWith("run."))).slice().reverse();
  return `<section class="panel">${panelHead("sessions","Run",stateChip(run.state))}<div class="run-bar"><div><span class="field-label">Session</span><strong>${esc(run.session||"Non publiée")}</strong></div><div><span class="field-label">Identifiant du run</span>${metaId(run.id)}</div><div><span class="field-label">Frame mem</span>${routeLink(missionRoute(m,"mem",run.frame),esc(m.frames.get(run.frame)?.path || run.frame),"mono-link")}</div></div>${runs.length>1?`<div class="run-choices">${runs.map(r=>routeLink(missionRoute(m,"run",r.frame,r.id),esc(r.id),"dep-link")).join("")}</div>`:""}
    <div class="prompt-box"><div class="kicker">${icon("prompt",15)}Prompt généré</div><p data-prompt>${esc(run.prompt||"La source ne publie pas le prompt de ce run.")}</p></div></section>
    <section class="panel">${panelHead("pulse",model.source==="daemon"?"Cycle du run":"Journal du run",`<span class="muted">${count(events.length,"événement")}</span>`)}<ol class="timeline">${events.map(e=>`<li><time>${e.revision ? "rév. "+e.revision : stamp(e.at)}</time><span class="timeline-dot"></span><div><strong>${esc(eventText(m,e))}</strong><small>${esc(e.kind)} · ${esc(e.id)}</small></div></li>`).join("")}</ol></section>`;
}
function evidenceView(m,tab,selected){
  const isObs=tab==="obs";
  const list=entries(isObs?m.observations:m.results).reverse();
  if(selected)list.sort((a,b)=>Number(b.id===selected)-Number(a.id===selected));
  return `<section class="panel">${panelHead(isObs?"eye":"evidence",isObs?"Observations de la mission":"Résultats de la mission",`<span class="count-pill">${list.length}</span>`)}${list.length?`<div class="evidence-list">${list.map(e=>`<article class="evidence ${e.id===selected?"focused":""}" data-evidence="${esc(e.id)}"><div class="evidence-meta">${metaId(e.id)}<time>${e.at?stamp(e.at)+" UTC":""}</time></div><h3>${esc(e.title)}</h3><p>${esc(e.detail)}</p>${e.artifact?`<code class="artifact">${icon("book",14)}${esc(e.artifact)}</code>`:""}<div class="evidence-links">${e.frame?routeLink(missionRoute(m,"mem",e.frame),icon("tree",14)+esc(m.frames.get(e.frame)?.path || e.frame),"cause-link"):""}${e.run?routeLink(missionRoute(m,"run",e.frame,e.run),icon("sessions",14)+esc(e.run),"cause-link"):""}</div></article>`).join("")}</div>`:empty(isObs?"Aucune observation publiée.":"Aucun résultat publié.")}</section>`;
}
function missionView(parts){
  const m=parts[1]?model.missions.get(parts[1]):model.missions.get(lastMission)||entries(model.missions)[0];
  if(!m)return hero("Mission introuvable","")+empty("Cette mission est absente du flux reçu.");
  lastMission=m.id;
  const tab=Object.hasOwn(sectionNames,parts[2])?parts[2]:"mem";
  const selected=m.frames.get(parts[3])||m.frames.get(entries(m.runs).find(r=>r.state==="active")?.frame)||entries(m.frames)[0];
  const options=entries(model.missions).map(x=>`<option value="${esc(x.id)}" ${x===m?"selected":""}>${esc(x.id)} · ${esc(x.title)}</option>`).join("");
  const goals=entries(model.objectives).filter(o=>(o.missions||[]).includes(m.id));
  const crumbs=`<div class="mission-context">${metaId(m.id)}${goals.map(o=>routeLink(["roadmap",o.id],icon("goal",14)+esc(o.title),"cause-link")).join("")}${stateChip(missionState(m))}</div>`;
  const tabs=`<nav class="tabs" aria-label="Sections de mission">${Object.entries(sectionNames).map(([k,label])=>routeLink(missionRoute(m,k,selected?.id),esc(label)+(k==="obs"?`<span>${m.observations.size}</span>`:k==="results"?`<span>${m.results.size}</span>`:""),k===tab?"current":"",k===tab?'aria-current="page"':"")).join("")}</nav>`;
  let body;
  if(tab==="run")body=runView(m,selected,parts[4]);
  else if(tab==="obs"||tab==="results")body=evidenceView(m,tab,parts[4]);
  else body=`<section class="panel">${panelHead("tree","Arbre mem",`<span class="muted">${count(m.frames.size,"frame")}</span>`)}<div class="mem-split"><div class="mem-tree">${memTree(m,selected)}</div><aside class="frame-inspector">${actionDetails(m,selected)}</aside></div></section><section class="panel">${panelHead("git","Évolution du plan",`<span class="count-pill">${m.changes.length}</span>`)}${changesView(m)}</section>`;
  return crumbs+hero(m.title,m.brief || (model.source==="daemon"?"Actions Swarm · observations mem et motifs de plan indisponibles via l’API v1.":""),`<div class="select-wrap"><select id="mission-select" aria-label="Choisir la mission">${options}</select></div>`)+tabs+body;
}

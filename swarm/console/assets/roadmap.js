function graphLevels(objectives) {
  const levels=new Map();
  const remaining=new Map(objectives.map(o=>[o.id,o]));
  while(remaining.size){
    const ready=[...remaining.values()].filter(o=>(o.requires||[]).every(k=>levels.has(k)));
    if(!ready.length) return null;
    ready.forEach(o=>{levels.set(o.id,Math.max(-1,...(o.requires||[]).map(k=>levels.get(k)))+1);remaining.delete(o.id)});
  }
  return levels;
}
function graph(objectives, selected) {
  if(!objectives.length)return empty("The source publishes no objective.");
  const levels=graphLevels(objectives);
  if(!levels||graphLayout==="list") return `<div class="goal-list">${objectives.map(o=>routeLink(["roadmap",o.id],
    `${metaId(o.id)}<strong>${esc(o.title)}</strong>${stateChip(objectiveState(o))}<small>${(o.requires||[]).length?"Requires "+esc(o.requires.join(", ")):"No prerequisite"}</small>`,
    "goal-list-row"+(selected.id===o.id?" chosen":""),`data-objective="${esc(o.id)}"`)).join("")}</div>`;
  if(matchMedia("(max-width:680px)").matches)return `<div class="map-preview">${graphMini(true)}</div>`;
  const columns=Math.max(...levels.values())+1, groups=Array.from({length:columns},()=>[]);
  objectives.forEach(o=>groups[levels.get(o.id)].push(o));
  const rows=Math.max(...groups.map(g=>g.length));
  const height=Math.max(254,rows*124+28), width=Math.max(680,columns*225);
  const positions=new Map(), gap=width/columns, box=Math.min(192,gap-38);
  groups.forEach((g,col)=>g.forEach((o,row)=>positions.set(o.id,{x:(col+.5)*gap,y:(row+.5)*height/g.length})));
  const lines=objectives.flatMap(to=>(to.requires||[]).map(k=>{
    const a=positions.get(k), b=positions.get(to.id), x1=a.x+box/2, x2=b.x-box/2;
    const d=`M ${x1} ${a.y} C ${(x1+x2)/2} ${a.y}, ${(x1+x2)/2} ${b.y}, ${x2-3} ${b.y}`;
    const selectedEdge=[to.id,k].includes(selected.id);
    return `<path d="${d}" fill="none" stroke="${selectedEdge?"#518768":"#9faea3"}" stroke-width="${selectedEdge?2:1.6}" marker-end="url(#${selectedEdge?"edge-on":"edge"})"/>`;
  })).join("");
  return `<div class="graph-scroll"><div class="graph" style="--graph-width:${width}px;height:${height}px"><svg class="edges" viewBox="0 0 ${width} ${height}" preserveAspectRatio="none" aria-hidden="true"><defs>${[["edge","#9faea3"],["edge-on","#518768"]].map(([id,c])=>`<marker id="${id}" markerWidth="5" markerHeight="7" refX="4" refY="3" orient="auto" markerUnits="userSpaceOnUse"><path d="M0 0l4 3-4 3" fill="none" stroke="${c}"/></marker>`).join("")}</defs>${lines}</svg>${objectives.map(o=>{
    const p=positions.get(o.id);
    return routeLink(["roadmap",o.id],`<span class="graph-id">${icon("goal",13)}${esc(o.id)}</span><strong>${esc(o.title)}</strong>${stateChip(objectiveState(o))}`,
      "node"+(o.id===selected.id?" chosen":""),`data-objective="${esc(o.id)}" ${selected.id===o.id?'aria-current="true"':""} style="left:${p.x/width*100}%;top:${p.y}px;width:${box/width*100}%"`);
  }).join("")}</div></div>`;
}
function roadmapView(parts) {
  const objectives=entries(model.objectives);
  const o=model.objectives.get(parts[1]) || objectives.find(x=>objectiveState(x)==="active") || objectives[0];
  const depCount=objectives.reduce((n,x)=>n+(x.requires||[]).length,0);
  const buttons=`<div class="toggle" role="group" aria-label="Layout">${[["graph","roadmap","Graph"],["list","list","List"]].map(([id,ic,title])=>`<button data-layout="${id}" aria-pressed="${graphLayout===id}" title="${title}">${icon(ic,15)}<span>${title}</span></button>`).join("")}</div>`;
  const title=model.roadmap.title || "Roadmap";
  const inspector=o?`<aside class="inspector"><div class="kicker">${icon("goal",15)}Selected objective</div><div class="inspector-id">${metaId(o.id)}${stateChip(objectiveState(o))}</div><h3>${esc(o.title)}</h3>
    ${(o.missions||[]).map(id=>model.missions.get(id)).filter(Boolean).map(m=>`<p>${esc(m.brief)}</p><div class="field-label">Mission</div><div class="linked-name">${metaId(m.id)}<strong>${esc(m.title)}</strong></div>${routeLink(missionRoute(m),icon("mission",16)+"Open the mission","primary")}`).join("")}
    <div class="dep"><span class="field-label">Prerequisites</span>${(o.requires||[]).length?(o.requires||[]).map(k=>routeLink(["roadmap",k],icon("git",14)+esc(k),"dep-link")).join(""):"<span>None</span>"}</div></aside>`:"";
  return hero("Roadmap",title,`<div class="hero-stat">${icon("git",17)}${count(depCount,"dependency","dependencies")}</div>`) +
    `<section class="panel">${panelHead("roadmap","Objective graph",buttons)}<div class="graph-split"><div class="graph-side">${graph(objectives,o)}<div class="graph-note"><span class="edge-sample"></span>Each prerequisite points to the objective that depends on it.<b>${count(objectives.length,"objective")}</b></div></div>${inspector}</div></section>`+
    `<section class="panel">${panelHead("mission","Missions",`<span class="muted">${count(activeRuns().length,"active session","active sessions")}</span>`)}<div class="table-wrap"><table class="mission-table"><thead><tr><th>Mission</th><th>Objective</th><th>Mem state</th><th>Session</th></tr></thead><tbody>${entries(model.missions).map(m=>{
      const goals=objectives.filter(g=>(g.missions||[]).includes(m.id));
      const runs=entries(m.runs).filter(r=>r.state==="active");
      return `<tr><td>${routeLink(missionRoute(m),metaId(m.id)+`<strong>${esc(m.title)}</strong>`,"mission-link")}</td><td>${goals.map(g=>routeLink(["roadmap",g.id],esc(g.title),"muted-link")).join(", ")||"None"}</td><td>${stateChip(missionState(m))}</td><td>${runs.map(r=>routeLink(missionRoute(m,"run",r.frame,r.id),esc(r.session||r.id),"mono-link")).join(", ")||'<span class="quiet">None</span>'}</td></tr>`;
    }).join("")}</tbody></table></div></section>`;
}

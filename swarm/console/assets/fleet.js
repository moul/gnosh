function fleetView(){
  const runs=allRuns(),active=activeRuns(),pending=decisions();
  const selected=fleetFilter==="active"?active:runs;
  const toggle=`<div class="toggle" role="group" aria-label="Session filter"><button data-filter="active" aria-pressed="${fleetFilter==="active"}">Active</button><button data-filter="all" aria-pressed="${fleetFilter==="all"}">All</button></div>`;
  const stats=[[active.length,"Active sessions","sessions","mint"],[new Set(active.map(x=>x.m.id)).size,"Missions in progress","mission","plain"],[pending.length,"Pending decisions","question","amber"]];
  return hero("Fleet","Gnosh sessions and decisions per mission.",offline?"":`<div class="ctx-links">${routeLink(["worker"],icon("worker",15)+"Workers","secondary small")}${routeLink(["session"],icon("session",15)+"Sessions","secondary small")}${routeLink(["attempts"],icon("list",15)+"Attempts","secondary small")}</div>`)+
    `<div class="stats">${stats.map(([value,label,ic,cls])=>`<div class="stat ${cls}"><span class="stat-icon">${icon(ic,19)}</span><div><strong>${value}</strong><span>${label}</span></div></div>`).join("")}</div>`+
    `<section class="panel">${panelHead("sessions","Sessions",toggle)}${sessionRows(selected)}</section><section class="panel">${panelHead("question","Pending decisions",`<span class="count-pill">${pending.length}</span>`)}${pending.length?pending.map(({m,d})=>`<article class="decision"><span class="decision-icon">${icon("question",22)}</span><div class="decision-body"><div class="evidence-meta">${metaId(d.id)}<span>${esc(m.title)}</span></div><h3>${esc(d.title)}</h3><p>${esc(d.detail)}</p>${causeLink(m,d)}</div>${routeLink(missionRoute(m,"mem",d.frame),"View the frame","secondary")}</article>`).join(""):empty("No pending decision published.")}</section>`;
}

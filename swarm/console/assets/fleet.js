function fleetView(){
  const runs=allRuns(),active=activeRuns(),pending=decisions();
  const selected=fleetFilter==="active"?active:runs;
  const toggle=`<div class="toggle" role="group" aria-label="Filtre de sessions"><button data-filter="active" aria-pressed="${fleetFilter==="active"}">Actives</button><button data-filter="all" aria-pressed="${fleetFilter==="all"}">Toutes</button></div>`;
  const stats=[[active.length,"Sessions actives","sessions","mint"],[new Set(active.map(x=>x.m.id)).size,"Missions en cours","mission","plain"],[pending.length,"Décisions en attente","question","amber"]];
  return hero("Flotte","Sessions Gnosh et décisions par mission.")+
    `<div class="stats">${stats.map(([value,label,ic,cls])=>`<div class="stat ${cls}"><span class="stat-icon">${icon(ic,19)}</span><div><strong>${value}</strong><span>${label}</span></div></div>`).join("")}</div>`+
    `<section class="panel">${panelHead("sessions","Sessions",toggle)}${sessionRows(selected)}</section><section class="panel">${panelHead("question","Décisions en attente",`<span class="count-pill">${pending.length}</span>`)}${pending.length?pending.map(({m,d})=>`<article class="decision"><span class="decision-icon">${icon("question",22)}</span><div class="decision-body"><div class="evidence-meta">${metaId(d.id)}<span>${esc(m.title)}</span></div><h3>${esc(d.title)}</h3><p>${esc(d.detail)}</p>${causeLink(m,d)}</div>${routeLink(missionRoute(m,"mem",d.frame),"Voir la frame","secondary")}</article>`).join(""):empty("Aucune décision en attente publiée.")}</section>`;
}

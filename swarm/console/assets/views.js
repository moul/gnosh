const paths={
  roadmap:'<rect x="2.5" y="9" width="5" height="6" rx="1.2"/><rect x="16" y="3" width="5" height="6" rx="1.2"/><rect x="16" y="15" width="5" height="6" rx="1.2"/><path d="M7.5 12h4.2V6H16m-4.3 6v6H16"/>',
  mission:'<path d="m3 7 9-5 9 5-9 5zM3 12l9 5 9-5M3 17l9 5 9-5"/>',
  fleet:'<rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M7 6.5h.01M7 17.5h.01M14 6.5h4M14 17.5h4"/>',
  check:'<path d="m5 12 4 4 10-10"/>', active:'<path d="M3 12h4l3-7 4 14 3-7h4"/>',
  lock:'<rect x="5.5" y="10" width="13" height="10" rx="2"/><path d="M8.5 10V7a3.5 3.5 0 0 1 7 0v3"/>',
  wait:'<circle cx="12" cy="12" r="8"/><path d="M12 7v5l3 2"/>', drop:'<path d="m7 7 10 10M17 7 7 17"/>',
  open:'<circle cx="12" cy="12" r="7"/>', goal:'<circle cx="12" cy="12" r="8"/><circle cx="12" cy="12" r="3"/>',
  sessions:'<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3m6 0h4"/>',
  git:'<circle cx="6" cy="5" r="2"/><circle cx="6" cy="19" r="2"/><circle cx="18" cy="6" r="2"/><path d="M6 7v10M8 16c5 0 10-2 10-8"/>',
  book:'<path d="M5 3h12l3 3v15H5zM15 3v5h5m-11 5h7m-7 4h5"/>',
  eye:'<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="2.5"/>',
  pulse:'<path d="M2 12h5l3-7 4 14 3-7h5"/>', evidence:'<path d="m4 8 8-4 8 4v9l-8 4-8-4zM4 8l8 4 8-4m-8 4v9"/>',
  question:'<path d="M4 4h16v13H9l-5 4zM9 8a3 3 0 0 1 6 0c0 2-3 2-3 4m0 2v.1"/>',
  signal:'<path d="M3 18h2v3H3zm5-5h2v8H8zm5-5h2v13h-2zm5-5h2v18h-2z" fill="currentColor" stroke="none"/>',
  tree:'<path d="M6 3v13a2 2 0 0 0 2 2h4M6 9h6"/><rect x="13" y="6" width="7" height="5" rx="1"/><rect x="13" y="15" width="7" height="5" rx="1"/>',
  prompt:'<path d="m4 6 5 6-5 6m8 0h8"/>', clock:'<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  list:'<path d="M9 6h12M9 12h12M9 18h12M3 6h1M3 12h1M3 18h1"/>',
  mem:'<path d="M5 4h14v16H5zM9 8h6M9 12h6M9 16h3"/>', graph:'<circle cx="5" cy="12" r="2.5"/><circle cx="19" cy="5" r="2.5"/><circle cx="19" cy="19" r="2.5"/><path d="M7.3 11 16.7 6M7.3 13l9.4 5"/>',
  history:'<path d="M3 12a9 9 0 1 0 3-6.7M3 4v4h4M12 8v4l3 2"/>', log:'<path d="M4 5h16M4 10h16M4 15h10M4 20h7"/>',
  metrics:'<path d="M4 20V10m5 10V4m5 16v-7m5 7V8"/>', doctor:'<path d="M12 21s-8-4.5-8-11a4.5 4.5 0 0 1 8-2.8A4.5 4.5 0 0 1 20 10c0 6.5-8 11-8 11zM9 11h6M12 8v6"/>',
  flag:'<path d="M5 21V4m1 1c5-4 7 4 14 0v9c-7 4-9-4-14 0"/>', minus:'<path d="M5 12h14"/>', plus:'<path d="M5 12h14M12 5v14"/>'
};
const esc=value=>String(value??"").replace(/[&<>"']/g,ch=>({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[ch]));
const icon=(key,size=18)=>`<svg class="icon" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths[key] || paths.open}</svg>`;
const statusIcon={active:"active",done:"check",waiting:"wait",blocked:"lock",dropped:"drop",failed:"drop",open:"open",unknown:"open"};
function stateChip(value) {
  const state=Object.hasOwn(states,value)?value:"unknown";
  return `<span class="chip ${state}">${icon(statusIcon[state],13)}${states[state]}</span>`;
}
const hash=(...parts)=>"#/"+parts.filter(v=>v!==undefined&&v!=="").map(v=>encodeURIComponent(v)).join("/");
const routeLink=(parts,label,cls="",attrs="")=>`<a href="${esc(hash(...parts))}" class="${cls}" ${attrs}>${label}</a>`;
const stamp=value=>value && Number.isFinite(Date.parse(value)) ? new Date(value).toISOString().slice(11,19) : "n/a";
const count=(n,one,many=one+"s")=>`${n} ${n===1?one:many}`;
const empty=message=>`<p class="empty">${esc(message)}</p>`;
const metaId=value=>`<span class="id">${esc(value)}</span>`;
const missionRoute=(m,tab="mem",frame,witness)=>["mission",m.id,tab,frame,witness];
const fleetLink=()=>routeLink(["fleet"],"View the fleet","text-link");
function panelHead(iconName,title,extra="") {
  return `<div class="panel-head"><h2>${icon(iconName)}${esc(title)}</h2>${extra}</div>`;
}
function hero(title,description,aside="") {
  return `<div class="hero"><div><h1>${esc(title)}</h1>${description?`<p>${esc(description)}</p>`:""}</div>${aside}</div>`;
}
function sessionRows(pairs) {
  if(!pairs.length) return empty("No session in this view.");
  return `<div class="table-wrap"><table class="session-table"><thead><tr><th>Session</th><th>Mission</th><th>Mem frame</th><th>Run</th><th>State</th></tr></thead><tbody>${pairs.map(({m,run})=>
    `<tr><td>${routeLink(missionRoute(m,"run",run.frame,run.id),icon("sessions",16)+`<span>${esc(run.session || run.id)}</span>`,"session-link")}</td><td>${routeLink(missionRoute(m,"mem",run.frame),esc(m.title),"muted-link")}</td><td><code>${esc(m.frames.get(run.frame)?.path || run.frame || "n/a")}</code></td><td>${routeLink(missionRoute(m,"run",run.frame,run.id),metaId(run.id),"run-link")}</td><td>${stateChip(run.state)}</td></tr>`).join("")}</tbody></table></div>`;
}
function readRoute() {
  let parts=[];
  try{parts=location.hash.replace(/^#\/?/,"").split("/").filter(Boolean).map(decodeURIComponent)}catch{}
  return parts;
}
function renderNav(section) {
  const targets=[
    ["roadmap","Roadmap",["roadmap"]],
    ["mission","Missions",["mission",model.missions.has(lastMission)?lastMission:[...model.missions.keys()][0]]],
    ["fleet","Fleet",["fleet"]],
    ["mem","Mem",["mem"]],
    ["graph","Graph",["graph"]],
    ["history","History",["history"]],
    ["log","Log",["log"]],
    ["metrics","Metrics",["metrics"]],
    ["doctor","Doctor",["doctor"]]
  ];
  document.getElementById("nav").innerHTML=targets.map(([key,label,route])=>routeLink(route,icon(key)+esc(label)+(key==="fleet"&&activeRuns().length?`<span class="nav-count">${activeRuns().length}</span>`:""),"nav-link"+(section===key?" selected":""),section===key?'aria-current="page"':"")).join("");
}

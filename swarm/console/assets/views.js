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
  flag:'<path d="M5 21V4m1 1c5-4 7 4 14 0v9c-7 4-9-4-14 0"/>', minus:'<path d="M5 12h14"/>', plus:'<path d="M5 12h14M12 5v14"/>',
  worker:'<rect x="6" y="6" width="12" height="12" rx="2"/><path d="M10 10h4v4h-4zM9 2v4m6-4v4M9 18v4m6-4v4M2 9h4m-4 6h4m12-6h4m-4 6h4"/>',
  session:'<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 8.5h18M7 13l2.5 2L7 17m5 0h4"/>',
  todo:'<rect x="3" y="4" width="6" height="6" rx="1"/><path d="m4.6 7 1.2 1.2L8 5.8M12 7h9M12 17h9"/><rect x="3" y="14" width="6" height="6" rx="1"/>',
  keyboard:'<rect x="2" y="6" width="20" height="12" rx="2"/><path d="M6 10h.01M10 10h.01M14 10h.01M18 10h.01M7 14h10"/>',
  sun:'<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4M2 12h2m16 0h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  moon:'<path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z"/>',
  overview:'<rect x="3" y="3" width="7" height="9" rx="1"/><rect x="14" y="3" width="7" height="5" rx="1"/><rect x="14" y="12" width="7" height="9" rx="1"/><rect x="3" y="16" width="7" height="5" rx="1"/>',
  copy:'<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3"/>',
  download:'<path d="M12 3v12m-5-5 5 5 5-5M4 20h16"/>', play:'<path d="M7 4v16l13-8z"/>', pause:'<path d="M8 4v16M16 4v16"/>',
  search:'<circle cx="11" cy="11" r="7"/><path d="m20 20-4-4"/>', chevron:'<path d="m9 6 6 6-6 6"/>',
  link:'<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>',
  diff:'<path d="M6 3v12M3 6h6M15 18h6M18 3v18"/>',
  loop:'<path d="M4 12a8 8 0 0 1 14-5.3M20 12a8 8 0 0 1-14 5.3"/><path d="M18 3v4h-4M6 21v-4h4"/>'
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
// Cross-links shared by every view. A todo page is #/todo/<mission>/<action id...>;
// the action id may hold '/', so it is split into route parts and rejoined.
const todoHref=(mission,action)=>hash("todo",mission,...String(action??"").split("/"));
const todoLink=(mission,action,label,cls="mono-link")=>action?`<a href="${esc(todoHref(mission,action))}" class="${cls}" title="Execution detail of ${esc(action)}">${label??`<code>${esc(action)}</code>`}</a>`:"";
const sessionLinkTo=(id,label,cls="mono-link")=>id?routeLink(["session",id],label??`<code>${esc(String(id).slice(0,16))}</code>`,cls,`title="Session ${esc(id)}"`):"";
const workerLinkTo=(w,label,cls="mono-link")=>w?routeLink(["worker",w],label??`<code>${esc(w)}</code>`,cls,`title="Worker ${esc(w)}"`):"";
// fmtSeconds prints a duration: "850 ms", "2 s", "4.5 s", "3 m 20 s", "1 h 5 m".
function fmtSeconds(s){
  if(!(s>=0))return "n/a";
  if(s<1)return Math.round(s*1000)+" ms";
  if(s<60)return (s<10?Math.round(s*10)/10:Math.round(s))+" s";
  const m=Math.floor(s/60);
  if(m<60)return `${m} m ${Math.floor(s%60)} s`;
  return `${Math.floor(m/60)} h ${m%60} m`;
}
function agoText(at){
  const d=(Date.now()-Date.parse(at))/1000;
  if(!Number.isFinite(d))return "n/a";
  return d<0?"in "+fmtSeconds(-d):d<1?"just now":fmtSeconds(d)+" ago";
}
// copyButton copies the text of the element whose id is target (see client.js).
const copyButton=(target,label="Copy")=>`<button type="button" class="copy-btn" data-copy="${esc(target)}" title="Copy to the clipboard">${icon("copy",13)}<span>${esc(label)}</span></button>`;
const copyLinkButton=href=>`<button type="button" class="copy-btn icon-only" data-copy-href="${esc(href)}" title="Copy the permalink" aria-label="Copy the permalink">${icon("link",13)}</button>`;
const domId=value=>String(value).replace(/[^A-Za-z0-9_-]/g,"_");
function sessionRows(pairs) {
  if(!pairs.length) return empty("No session in this view.");
  return `<div class="table-wrap"><table class="session-table"><thead><tr><th>Session</th><th>Mission</th><th>Mem frame</th><th>Run</th><th>State</th><th>Detail</th></tr></thead><tbody>${pairs.map(({m,run})=>
    `<tr class="kb-row"><td>${routeLink(missionRoute(m,"run",run.frame,run.id),icon("sessions",16)+`<span>${esc(run.session || run.id)}</span>`,"session-link")}</td><td>${routeLink(missionRoute(m,"mem",run.frame),esc(m.title),"muted-link")}</td><td><code>${esc(m.frames.get(run.frame)?.path || run.frame || "n/a")}</code></td><td>${routeLink(["run",run.id],metaId(run.id),"run-link")}</td><td>${stateChip(run.state)}</td><td class="link-cell">${todoLink(m.id,run.frame,icon("todo",14)+"Execution","text-link")}${run.session?sessionLinkTo(run.session,icon("session",14)+"Session","text-link"):""}</td></tr>`).join("")}</tbody></table></div>`;
}
function readRoute() {
  let parts=[];
  try{parts=location.hash.replace(/^#\/?/,"").split("/").filter(Boolean).map(decodeURIComponent)}catch{}
  return parts.length?parts:["live"];
}
const navGroups=[
  ["Workspace",[["evolution","Evolution","loop"],["overview","Home","overview"],["live","Live","active"],["graph","Graph","graph"],["timeline","Timeline","clock"],["replay","Graph replay","play"]]],
  ["Planning",[["roadmap","Objectives","roadmap"],["goals","Goals","goal"],["mission","Missions","mission"],["notes","Notes","book"]]],
  ["Execution",[["attempts","Runs","sessions"],["fleet","Fleet","fleet"],["worker","Workers","worker"],["session","Sessions","session"],["mem","Memory","mem"]]],
  ["Diagnostics",[["versions","Versions","git"],["history","History","history"],["log","Log","log"],["metrics","Metrics","metrics"],["doctor","Doctor","doctor"]]]
];
const desktopNav=matchMedia("(min-width:1024px)");
const sidebar=document.getElementById("sidebar");
const navSize=document.getElementById("nav-size");
const navOpen=document.getElementById("nav-open");
try{document.body.classList.toggle("nav-small",localStorage.getItem("swarm-nav-small")==="1")}catch{}
function sizeNav(){
  const small=document.body.classList.contains("nav-small");
  const label=desktopNav.matches?(small?"Expand sidebar":"Collapse sidebar"):"Close navigation";
  navSize.title=label;
  navSize.setAttribute("aria-label",label);
  navSize.innerHTML=icon(desktopNav.matches?"chevron":"drop",16);
  navSize.setAttribute("aria-expanded",String(!desktopNav.matches||!small));
}
function drawer(open,returnFocus=false){
  document.body.classList.toggle("drawer-open",open);
  document.querySelector(".nav-shade").hidden=!open;
  navOpen.setAttribute("aria-expanded",String(open));
  for(const el of document.querySelectorAll("body>main,body>header,body>footer"))el.inert=open;
  if(open)navSize.focus({preventScroll:true});
  else if(returnFocus)navOpen.focus({preventScroll:true});
}
navSize.onclick=()=>{
  if(!desktopNav.matches){drawer(false,true);return}
  const small=document.body.classList.toggle("nav-small");
  try{localStorage.setItem("swarm-nav-small",small?"1":"0")}catch{}
  sizeNav();
};
navOpen.onclick=()=>drawer(true);
document.querySelector(".nav-shade").onclick=()=>drawer(false,true);
sidebar.addEventListener("click",e=>{if(e.target.closest("a")&&!desktopNav.matches)drawer(false,true)});
desktopNav.addEventListener("change",()=>{drawer(false);sizeNav()});
sizeNav();
function renderNav(section){
  const nav=document.getElementById("nav");
  if(nav.dataset.section===section)return;
  nav.dataset.section=section;
  const current=({run:"attempts",todo:"mission"})[section]||section;
  document.getElementById("section-name").textContent=navGroups.flatMap(g=>g[1]).find(v=>v[0]===current)?.[1]||section;
  nav.innerHTML=navGroups.map(([group,items])=>`<section aria-label="${group}"><h2>${group}</h2>${items.map(([key,label,ic])=>routeLink([key],icon(ic,17)+`<span>${label}</span>`,"mast-link"+(current===key?" current":""),`title="${label}" aria-label="${label}" ${current===key?'aria-current="page"':""}`)).join("")}</section>`).join("");
}

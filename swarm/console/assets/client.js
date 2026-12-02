let model=newModel(),lastMission="",fleetFilter="active",graphLayout="graph";
let online=false,failures=0,needsReset=false;
const fixture=JSON.parse(document.getElementById("fixture").textContent);
const offline=fixture!==null;
const sourceName=document.getElementById("source-name"),sourceDetail=document.getElementById("source-detail");
const stateBar=document.getElementById("link-state"),advance=document.getElementById("advance");
function statusDisplay(){
  const title=offline?"Offline demo":online?(model.source==="simulator"?"Demo feed":"Live feed"):failures?"Reconnecting…":"Connecting…";
  const klass=offline?"demo":online?"live":"stale";
  if(stateBar.dataset.mode!==klass || stateBar.textContent!==title){
    stateBar.dataset.mode=klass;stateBar.innerHTML=`<i></i><span>${esc(title)}</span>`;
  }
  sourceName.textContent=offline?"Test journal":model.source==="daemon"?"Swarm daemon":model.source==="simulator"?"Simulator":"Local source";
  sourceDetail.textContent=model.stream?`Cursor ${model.cursor}`:"Waiting for the feed";
  if(!offline&&failures)sourceDetail.textContent=model.stream?`Last cursor received · ${model.cursor}`:"Daemon unavailable";
  document.body.dataset.cursor=String(model.cursor);
  document.body.dataset.source=offline?"offline":model.source;
  if(offline){advance.hidden=false;advance.textContent=model.cursor===fixture.events.length?"Restart the demo":"Next event";}
}
function render(){
  const parts=readRoute(), section=parts[0];
  const main=document.getElementById("main"), focused=document.activeElement;
  const sameRoute=main.dataset.route===location.hash;
  main.dataset.route=location.hash;
  main.dataset.section=section;
  const href=focused?.getAttribute("href"),focusKey=focused?.dataset.layout||focused?.dataset.filter;
  const focusID=focused?.id;
  // Keep the caret of a search box and the scroll of scrollable boxes across renders.
  let caret=null;
  try{if(focusID&&typeof focused.selectionStart==="number")caret=[focused.selectionStart,focused.selectionEnd]}catch{}
  const openQueues=[...main.querySelectorAll("details[data-queue][open]")].map(el=>el.dataset.queue);
  const scrolls=[...main.querySelectorAll("[data-keep-scroll][id]")].map(el=>[el.id,el.scrollTop,el.scrollLeft]);
  if(!model.stream)main.innerHTML=hero("Swarm Console","")+empty(failures?"Waiting for the daemon. The console reconnects automatically.":"Loading the feed…");
  else {
    if(!lastMission)lastMission=entries(model.missions).find(m=>missionState(m)==="active")?.id||entries(model.missions)[0]?.id;
    main.innerHTML=section==="mission"?missionView(parts):section==="fleet"?fleetView():insightSections.includes(section)?insightView(parts):section==="roadmap"?roadmapView(parts):hero("Page unavailable","")+routeLink(["overview"],"Return home","secondary");
  }
  if(matchMedia("(max-width:680px)").matches){
    for(const table of main.querySelectorAll(".table-wrap table")){
      const headers=Array.from(table.tHead?.rows[0]?.cells||[],cell=>cell.textContent.trim());
      for(const row of table.tBodies[0]?.rows||[]){
        for(const cell of row.cells)cell.dataset.column=headers[cell.cellIndex]||"";
      }
    }
  }
  renderNav(section);statusDisplay();
  if(sameRoute)for(const [id,top,left] of scrolls){const el=document.getElementById(id);if(el){el.scrollTop=top;el.scrollLeft=left}}
  if(sameRoute)for(const el of main.querySelectorAll("details[data-queue]"))el.open=openQueues.includes(el.dataset.queue);
  if(section==="graph")bindExplorer();
  const box=document.getElementById("log-box");
  if(box&&insight.log.follow&&!(section==="log"&&parts[1]==="line"))box.scrollTop=box.scrollHeight;
  if(model.stream&&insightSections.includes(section)&&!offline)insightAfterRender(section,parts);
  const label={mission:"Missions",fleet:"Fleet",roadmap:"Roadmap",...sectionTitle}[section];
  document.title=`${document.querySelector("h1")?.textContent || label} · Swarm`;
  if(focused && !focused.isConnected){
    const same=focusID&&document.getElementById(focusID)||(href?[...document.querySelectorAll("a[href]")].find(a=>a.getAttribute("href")===href):focusKey?[...document.querySelectorAll("button")].find(b=>(b.dataset.layout||b.dataset.filter)===focusKey):null);
    same?.focus({preventScroll:true});
    if(same&&caret)try{same.setSelectionRange(caret[0],caret[1])}catch{}
  }
  if(kbIndex>=0)markRow(kbIndex,false);
}
// ---------------------------------------------------------------- theme
function applyTheme(t){
  document.documentElement.dataset.theme=t;
  const b=document.getElementById("theme-toggle");
  if(b){b.innerHTML=icon(t==="dark"?"sun":"moon",17);b.setAttribute("aria-label",t==="dark"?"Switch to the light theme":"Switch to the dark theme");b.title=b.getAttribute("aria-label")+" (t)"}
}
function storedTheme(){try{const t=localStorage.getItem("swarm-theme");return t==="dark"||t==="light"?t:""}catch{return ""}}
const darkQuery=matchMedia("(prefers-color-scheme: dark)");
function toggleTheme(){
  const t=document.documentElement.dataset.theme==="dark"?"light":"dark";
  try{localStorage.setItem("swarm-theme",t)}catch{}
  applyTheme(t);
}
applyTheme(storedTheme()||(darkQuery.matches?"dark":"light"));
darkQuery.addEventListener?.("change",e=>{if(!storedTheme())applyTheme(e.matches?"dark":"light")});
document.getElementById("theme-toggle")?.addEventListener("click",toggleTheme);
// ---------------------------------------------------------------- copy
async function copyFrom(button,text,el){
  const say=msg=>{const s=button.querySelector("span");if(s){const old=s.textContent;s.textContent=msg;setTimeout(()=>s.textContent=old,1400)}else{button.title=msg}button.classList.add("done");setTimeout(()=>button.classList.remove("done"),1400)};
  try{await navigator.clipboard.writeText(text);say("Copied")}
  catch{
    // No clipboard (insecure context, denied): select the text so Ctrl+C works.
    if(el){const r=document.createRange();r.selectNodeContents(el);const s=getSelection();s.removeAllRanges();s.addRange(r)}
    let ok=false;try{ok=document.execCommand("copy")}catch{}
    say(ok?"Copied":"Selected: press Ctrl+C");
  }
}
document.addEventListener("click",event=>{
  const b=event.target.closest("[data-copy],[data-copy-href]");
  if(!b)return;
  event.preventDefault();
  if(b.dataset.copyHref!==undefined){const h=b.dataset.copyHref;copyFrom(b,h.startsWith("#")?location.href.split("#")[0]+h:h,null);return}
  const el=document.getElementById(b.dataset.copy);
  if(el)copyFrom(b,el.textContent,el);
});
// ---------------------------------------------------------------- keyboard
const goKeys={o:"overview",i:"timeline",r:"roadmap",m:"mission",f:"fleet",e:"mem",g:"graph",h:"history",l:"log",x:"metrics",d:"doctor"};
const keyHelp=[["g then o","Home"],["g then i","Timeline"],["＋ / −","Zoom the graph"],["0","Fit the graph"],["Esc","Up one graph level"],["g then r","Roadmap"],["g then m","Missions"],["g then f","Fleet"],["g then e","Mem"],["g then g","Graph"],["g then h","History"],["g then l","Log"],["g then x","Metrics"],["g then d","Doctor"],["/","Focus the search box of the page"],["j / k","Next / previous row"],["Enter","Open the chosen row"],["t","Toggle the dark or light theme"],["?","Show or hide this help"],["Esc","Close the help, leave a field"]];
let goPending=0,kbIndex=-1;
function sectionHash(key){
  if(key==="mission")return hash("mission",lastMission);
  return hash(key);
}
function toggleHelp(force){
  const o=document.getElementById("help-overlay");
  if(!o)return;
  const show=force??o.hidden;
  if(show){o.innerHTML=`<div class="help-card" role="document"><div class="panel-head"><h2 id="help-title">${icon("keyboard")}Keyboard shortcuts</h2><button type="button" class="secondary small" data-help-close>Close</button></div><dl class="keys">${keyHelp.map(([k,d])=>`<dt>${k.split(" ").map(p=>p==="then"||p==="/"&&k!=="/"?`<span>${p}</span>`:`<kbd>${esc(p)}</kbd>`).join(" ")}</dt><dd>${esc(d)}</dd>`).join("")}</dl></div>`;o.hidden=false;o.querySelector("[data-help-close]").focus()}
  else {o.hidden=true;document.getElementById("help-toggle").focus()}
}
document.getElementById("help-overlay")?.addEventListener("click",e=>{if(e.target.id==="help-overlay"||e.target.closest("[data-help-close]"))toggleHelp(false)});
document.getElementById("help-toggle")?.addEventListener("click",()=>toggleHelp());
function kbRows(){return [...document.querySelectorAll("#main .kb-row")].filter(el=>el.offsetParent!==null)}
function markRow(i,move=true){
  const rows=kbRows();
  document.querySelectorAll(".kb-focus").forEach(el=>el.classList.remove("kb-focus"));
  if(!rows.length){kbIndex=-1;return}
  kbIndex=Math.max(0,Math.min(i,rows.length-1));
  const row=rows[kbIndex];
  row.classList.add("kb-focus");
  if(move)row.scrollIntoView({block:"nearest"});
}
document.addEventListener("keydown",e=>{
  if(e.ctrlKey||e.metaKey||e.altKey)return;
  const typing=e.target.closest?.("input,textarea,select,[contenteditable]");
  if(e.key==="Escape"){
    const o=document.getElementById("help-overlay");
    if(o&&!o.hidden){toggleHelp(false);e.preventDefault()}
    else if(typing)e.target.blur();
    else if(document.querySelector(".more-nav[open]"))document.querySelector(".more-nav").open=false;
    else if(readRoute()[0]==="graph"&&readRoute().length>1)location.hash=graphScene().up;
    else if(kbIndex>=0){kbIndex=-1;document.querySelectorAll(".kb-focus").forEach(el=>el.classList.remove("kb-focus"))}
    return;
  }
  if(typing||!document.getElementById("help-overlay").hidden)return;
  if(readRoute()[0]==="graph"&&["0","=","+","-"].includes(e.key)){
    e.preventDefault();graphControl(e.key==="0"?"fit":e.key==="-"?"out":"in");return;
  }
  if(goPending){
    clearTimeout(goPending);goPending=0;
    if(goKeys[e.key]){e.preventDefault();location.hash=sectionHash(goKeys[e.key]);return}
  }
  if(e.key==="g"){goPending=setTimeout(()=>goPending=0,1500);return}
  if(e.key==="/"){const s=document.querySelector("#main [data-search]")||document.querySelector("#main input[type=search],#main input:not([type=range])");if(s){e.preventDefault();s.focus();s.select?.()}return}
  if(e.key==="?"){e.preventDefault();toggleHelp();return}
  if(e.key==="t"){toggleTheme();return}
  if(e.key==="j"||e.key==="k"){e.preventDefault();markRow(kbIndex<0?0:kbIndex+(e.key==="j"?1:-1));return}
  if(e.key==="Enter"&&kbIndex>=0&&e.target===document.body){
    const row=kbRows()[kbIndex];
    if(!row)return;
    e.preventDefault();
    if(row.tagName==="DETAILS")row.open=!row.open;
    else (row.matches("a[href]")?row:row.querySelector("a[href]"))?.click();
  }
});
function replay(through,reset){
  const from=reset?0:model.cursor;
  model=applyBatch(model,{protocol:fixture.protocol,stream:fixture.stream,source:"offline",cursor:through,reset,events:fixture.events.slice(from,through)});
  render();
}
advance.addEventListener("click",()=>model.cursor===fixture.events.length?replay(fixture.initial,true):replay(model.cursor+1,false));
document.addEventListener("click",event=>{
  const button=event.target.closest("button");
  if(button?.dataset.layout){graphLayout=button.dataset.layout;render();}
  if(button?.dataset.filter){fleetFilter=button.dataset.filter;render();}
});
document.addEventListener("change",event=>{
  if(event.target.id==="mission-select")location.hash=hash("mission",event.target.value);
});
window.addEventListener("hashchange",()=>{kbIndex=-1;render();window.scrollTo(0,0);refreshInsight()});
let nextProjectList=0;
async function poll(){
  try{
    const params=new URLSearchParams({after:String(needsReset?0:model.cursor),stream:needsReset?"":model.stream});
    const response=await fetch(apiURL("/console/v1/feed?"+params),{cache:"no-store",signal:AbortSignal.timeout(6000)});
    if(!response.ok)throw Error(`HTTP ${response.status}`);
    const batch=await response.json();
    const before=model.cursor,stream=model.stream;
    try{model=applyBatch(model,batch);}catch(error){needsReset=true;throw error;}
    if(batch.source==="daemon" && Date.now()>=nextProjectList){
      nextProjectList=Date.now()+15000;
      await projectSwitcher();
    }
    const refresh=!online||batch.reset||before!==model.cursor||stream!==model.stream;
    online=true;failures=0;needsReset=false;
    if(refresh)renderSoon();else statusDisplay();
    if(!stream)refreshInsight();
  }catch{
    online=false;failures++;
    if(failures===1)renderSoon();else statusDisplay();
  }
  setTimeout(poll,Math.min(5000,700*2**Math.min(failures,3)));
}
matchMedia("(max-width:680px)").addEventListener("change",()=>render());
if(offline)replay(fixture.initial,true);
else{render();poll();refreshInsight();}

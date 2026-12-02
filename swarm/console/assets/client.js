let model=newModel(),lastMission="",fleetFilter="active",graphLayout="graph";
let online=false,failures=0,needsReset=false;
const fixture=JSON.parse(document.getElementById("fixture").textContent);
const offline=fixture!==null;
const sourceName=document.getElementById("source-name"),sourceDetail=document.getElementById("source-detail");
const stateBar=document.getElementById("link-state"),advance=document.getElementById("advance");
function statusDisplay(){
  const title=offline?"Offline demo":online?"Live feed":failures?"Reconnecting…":"Connecting…";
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
  const footer=document.getElementById("footer");
  const label=offline?"Embedded synthetic journal":model.source==="daemon"?"Local Swarm API · read-only":"Synthetic journal · read-only";
  footer.innerHTML=`<span>${icon("signal",13)} ${esc(label)}</span><span>${model.stream?`Cursor ${model.cursor}`:""}</span>`;
}
function render(){
  const parts=readRoute(), section=parts[0]==="mission"?"mission":parts[0]==="fleet"?"fleet":insightSections.includes(parts[0])?parts[0]:"roadmap";
  const main=document.getElementById("main"), focused=document.activeElement;
  const href=focused?.getAttribute("href"),focusKey=focused?.dataset.layout||focused?.dataset.filter;
  const focusID=focused?.id;
  if(!model.stream)main.innerHTML=hero("Swarm Console","")+empty(failures?"Waiting for the daemon. The console reconnects automatically.":"Loading the feed…");
  else {
    if(!lastMission)lastMission=entries(model.missions).find(m=>missionState(m)==="active")?.id||entries(model.missions)[0]?.id;
    main.innerHTML=section==="mission"?missionView(parts):section==="fleet"?fleetView():insightSections.includes(section)?insightView(parts):roadmapView(parts);
  }
  renderNav(section);statusDisplay();
  if(section==="graph")bindExplorer();
  const box=document.getElementById("log-box");
  if(box&&insight.log.follow)box.scrollTop=box.scrollHeight;
  if(parts[0]==="mem"&&parts[3])document.getElementById("todo-"+parts[3])?.scrollIntoView({block:"center"});
  const label={mission:"Missions",fleet:"Fleet",roadmap:"Roadmap",...sectionTitle}[section];
  document.getElementById("crumb").textContent=label;
  document.title=`${document.querySelector("h1")?.textContent || label} · Swarm`;
  if(focused && !focused.isConnected){
    const same=href?[...document.querySelectorAll("a[href]")].find(a=>a.getAttribute("href")===href):focusKey?[...document.querySelectorAll("button")].find(b=>(b.dataset.layout||b.dataset.filter)===focusKey):focusID?document.getElementById(focusID):null;
    same?.focus({preventScroll:true});
  }
}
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
window.addEventListener("hashchange",()=>{render();window.scrollTo(0,0);refreshInsight()});
async function poll(){
  try{
    const params=new URLSearchParams({after:String(needsReset?0:model.cursor),stream:needsReset?"":model.stream});
    const response=await fetch("/console/v1/feed?"+params,{cache:"no-store",signal:AbortSignal.timeout(6000)});
    if(!response.ok)throw Error(`HTTP ${response.status}`);
    const batch=await response.json();
    const before=model.cursor,stream=model.stream;
    try{model=applyBatch(model,batch);}catch(error){needsReset=true;throw error;}
    const refresh=!online||batch.reset||before!==model.cursor||stream!==model.stream;
    online=true;failures=0;needsReset=false;
    if(refresh)render();else statusDisplay();
  }catch{
    online=false;failures++;
    if(!model.stream&&failures===1)render();else statusDisplay();
  }
  setTimeout(poll,Math.min(5000,700*2**Math.min(failures,3)));
}
if(offline)replay(fixture.initial,true);
else{render();poll();refreshInsight();}

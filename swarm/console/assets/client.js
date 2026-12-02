let model=newModel(),lastMission="",fleetFilter="active",graphLayout="graph";
let online=false,failures=0,needsReset=false;
const fixture=JSON.parse(document.getElementById("fixture").textContent);
const offline=fixture!==null;
const sourceName=document.getElementById("source-name"),sourceDetail=document.getElementById("source-detail");
const stateBar=document.getElementById("link-state"),advance=document.getElementById("advance");
function statusDisplay(){
  const title=offline?"Démo autonome":online?"Flux connecté":failures?"Reconnexion…":"Connexion…";
  const klass=offline?"demo":online?"live":"stale";
  if(stateBar.dataset.mode!==klass || stateBar.textContent!==title){
    stateBar.dataset.mode=klass;stateBar.innerHTML=`<i></i><span>${esc(title)}</span>`;
  }
  sourceName.textContent=offline?"Journal de test":model.source==="daemon"?"Daemon Swarm":model.source==="simulator"?"Simulateur":"Source locale";
  sourceDetail.textContent=model.stream?`Curseur ${model.cursor}`:"En attente du flux";
  if(!offline&&failures)sourceDetail.textContent=model.stream?`Dernier curseur reçu · ${model.cursor}`:"Daemon indisponible";
  document.body.dataset.cursor=String(model.cursor);
  document.body.dataset.source=offline?"offline":model.source;
  if(offline){advance.hidden=false;advance.textContent=model.cursor===fixture.events.length?"Recommencer la démo":"Événement suivant";}
  const footer=document.getElementById("footer");
  const label=offline?"Journal synthétique embarqué":model.source==="daemon"?"API locale Swarm · lecture seule":"Journal synthétique · lecture seule";
  footer.innerHTML=`<span>${icon("signal",13)} ${esc(label)}</span><span>${model.stream?`Curseur ${model.cursor}`:""}</span>`;
}
function render(){
  const parts=readRoute(), section=parts[0]==="mission"?"mission":parts[0]==="flotte"?"fleet":"roadmap";
  const main=document.getElementById("main"), focused=document.activeElement;
  const href=focused?.getAttribute("href"),focusKey=focused?.dataset.layout||focused?.dataset.filter;
  const focusID=focused?.id;
  if(!model.stream)main.innerHTML=hero("Console Swarm","")+empty(failures?"Connexion au daemon en attente. La reprise est automatique.":"Chargement du flux…");
  else {
    if(!lastMission)lastMission=entries(model.missions).find(m=>missionState(m)==="active")?.id||entries(model.missions)[0]?.id;
    main.innerHTML=section==="mission"?missionView(parts):section==="fleet"?fleetView():roadmapView(parts);
  }
  renderNav(section);statusDisplay();
  const label={mission:"Missions",fleet:"Flotte",roadmap:"Roadmap"}[section];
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
window.addEventListener("hashchange",()=>{render();window.scrollTo(0,0)});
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
else{render();poll();}

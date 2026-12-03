// The feed owns todo state. The live window supplies attempt times and the
// three most recent conversational events without fetching entire run files.
insightSections.push("live");
sectionTitle.live="Live";
sectionViews.live=liveView;
sectionLoaders.live=async()=>{
  if(model.source!=="daemon")return;
  const [window,status]=await Promise.all([getJSON("/console/v1/live"),getJSON("/console/v1/autopilot/status").catch(()=>null)]);
  lastLiveTime=Date.parse(window.now);
  insight.data.live={runs:window.runs,status};
};
let liveSpan=5*60000,lastLiveTime=0;
let liveReview=null,liveOffset=liveSpan;
function fixtureRuns(){
  return allRuns().map(({m,run})=>{
    const log=m.events.filter(e=>e.id===run.id||e.run===run.id);
    const turns=log.flatMap(e=>e.run_events|| (e.kind==="run.log"?[{kind:"update",text:e.text}]:[]))
      .filter(e=>["prompt","user","assistant","update","call","result"].includes(e.kind))
      .map(e=>({kind:e.kind,text:e.kind==="call"?e.name:e.text})).slice(-3);
    return {mission:m.id,action:run.frame,worker:run.worker||run.session,run_key:run.id,
      started_at:run.at,ended_at:log.find(e=>e.kind==="run.ended")?.at,
      outcome:run.state==="active"?"running":run.state==="done"?"succeeded":run.state,turns};
  });
}
function liveClock(){
  if(model.source!=="daemon")return Date.parse(model.events.at(-1)?.at);
  return online?Date.now()+insight.skew:lastLiveTime||Date.now();
}
function liveRuns(){
  if(model.source!=="daemon")return fixtureRuns();
  const runs=insight.data.live?.runs||[],known=new Set(runs.map(r=>r.run_key));
  // A dispatch can reach the mission feed before the next trace read.
  const starting=activeRuns().filter(({run})=>!known.has(run.id)).map(({m,run})=>({
    mission:m.id,action:run.frame,worker:run.worker,run_key:run.id,started_at:run.at,outcome:run.state==="waiting"?"waiting":"running"
  }));
  return runs.concat(starting);
}
const liveNames={queued:"Queued",running:"Running",gate:"At gate",done:"Done",failed:"Failed"};
const liveIcons={queued:"list",running:"pulse",gate:"lock",done:"check",failed:"drop"};
const liveRoles={prompt:"Task",user:"User",assistant:"Assistant",update:"Update",call:"Tool",result:"Result"};
const liveLane=outcome=>({running:"running",waiting:"gate",succeeded:"done"})[outcome]||"failed";
function liveGroups(runs){
  const groups={queued:[],running:[],gate:[],done:[],failed:[]},latest=new Map();
  for(const r of runs)latest.set(frameHref(r.mission,r.action),r);
  function card(state,m,f,r,key){
    const href=r?hash("run",r.run_key):frameHref(m.id,f.id);
    const last=r?.turns?.at(-1),worker=r?.worker||"Assigning worker";
    const transcript=r?.turns?.slice(-3).map(t=>`<li><b>${esc(liveRoles[t.kind]||"Event")}</b><span>${esc(t.text)}</span></li>`).join("");
    const activity=r?.current_tool?"Calling "+r.current_tool:last?(liveRoles[last.kind]||"Event")+" · "+last.text:"Waiting for a session update";
    groups[state].push(`<a href="${esc(href)}" class="live-card" data-motion="${esc(key)}" data-outcome="${state}" ${r?`data-run-key="${esc(r.run_key)}"`:""}>
      ${r?.outcome==="waiting"?outcomeChip(r.outcome):""}
      ${state==="running"?`<div class="live-worker">${icon("worker",16)}<b>${esc(worker)}</b><span class="activity-light"></span></div>`:""}
      <small>${esc(m.title||m.id)}</small><strong>${esc(f.title||f.id)}</strong>
      ${state==="running"?`<div class="live-activity" title="${esc(activity)}">${esc(activity)}</div><ol class="mini-transcript" aria-label="Recent conversation">${transcript||"<li>Waiting for conversation…</li>"}</ol>`:""}
    </a>`);
  }
  for(const r of [...runs].reverse()){
    const m=model.missions.get(r.mission)||{id:r.mission},f=m.frames?.get(r.action)||{id:r.action};
    const key=frameHref(m.id,f.id);
    const previousAttempt=latest.get(key)!==r||r.ended_at&&["open","waiting","blocked"].includes(f.state);
    card(liveLane(r.outcome),m,f,r,previousAttempt?hash("run",r.run_key):key);
  }
  for(const m of model.missions.values()){
    const parents=new Set(entries(m.frames).map(f=>f.parent));
    for(const f of m.frames.values()){
      const key=frameHref(m.id,f.id);
      if(openOutcome(latest.get(key)?.outcome)||model.source!=="daemon"&&parents.has(f.id))continue;
      if(f.state==="waiting")card("gate",m,f,null,key);
      else if(["open","blocked"].includes(f.state))card("queued",m,f,null,key);
      else if(!latest.has(key)&&model.source!=="daemon"&&["done","failed"].includes(f.state))card(f.state,m,f,null,key);
    }
  }
  return groups;
}
const liveTime=t=>new Date(t).toISOString().slice(11,19);
function liveStrip(snapshot,offset){
  const {now,runs}=snapshot,start=now-liveSpan,at=start+offset;
  const filtered=runs.filter(r=>Date.parse(r.started_at)<=now&&(!r.ended_at||Date.parse(r.ended_at)>=start));
  const lanes=new Map(),active=[];
  for(const r of filtered){
    const worker=r.worker||"Unassigned";
    if(!lanes.has(worker))lanes.set(worker,[]);
    const begins=Date.parse(r.started_at),ends=r.ended_at?Date.parse(r.ended_at):now;
    if(begins<=at&&(!r.ended_at||ends>at))active.push(r);
    const left=Math.max(0,100*(begins-start)/liveSpan),right=Math.min(100,100*(ends-start)/liveSpan);
    const state=liveLane(r.outcome);
    const title=r.mission+" / "+r.action+" · "+r.outcome+" · "+liveTime(begins)+" – "+(r.ended_at?liveTime(ends):"now");
    lanes.get(worker).push(`<a href="${esc(hash("run",r.run_key))}" class="strip-bar" data-outcome="${state}" style="left:${left}%;width:${Math.max(0,right-left)}%" title="${esc(title)}" aria-label="${esc(title)}"></a>`);
  }
  const lines=[...lanes].map(([w,bars])=>`<div class="strip-lane"><span title="${esc(w)}">${esc(w)}</span><div class="strip-track">${bars.join("")}</div></div>`).join("");
  return `<div id="strip-rows" class="strip-rows" data-keep-scroll style="--cursor:${offset/liveSpan*100}%">${lines||empty("No runs in this window.")}</div>
    <div class="strip-axis"><time>${liveTime(start)} UTC</time><b>${liveReview?"Window end":"Now"} · ${liveTime(now)}</b></div>
    ${liveReview?`<div class="strip-at"><b>${liveTime(at)} UTC</b> ${active.length?active.map(r=>routeLink(["run",r.run_key],esc(r.action),"text-link")).join(" · "):"No active runs"}</div>`:""}`;
}
function liveView(){
  const runs=liveRuns(),now=liveClock(),groups=liveGroups(runs);
  function lane(state){
    const cards=groups[state],label=liveNames[state];
    return `<section class="live-lane lane-${state}" data-outcome="${state}"><header>${icon(liveIcons[state],15)}<h2>${label}</h2><b>${cards.length}</b></header>
      <div class="lane-cards" id="lane-${state}" data-keep-scroll>${cards.join("")||empty(({queued:"Queue clear",running:"Workers are idle",gate:"No open gates",done:"No recent completions",failed:"No recent failures"})[state])}</div></section>`;
  }
  const status=insight.data.live?.status;
  const workers=runs.filter(r=>openOutcome(r.outcome)).sort((a,b)=>(a.worker||"").localeCompare(b.worker||"",undefined,{numeric:true}));
  const roster=workers.map(r=>{
    const activity=r.outcome==="waiting"?"Needs input":r.current_tool||r.turns?.at(-1)?.text||r.action;
    return routeLink(["run",r.run_key],icon("worker",14)+`<b>${esc(r.worker||r.action)}</b><span>${esc(activity)}</span>`,"roster-worker",`title="${esc(activity)}"`);
  }).join("");
  const rangePicker=`<label class="time-label">Window <select id="live-span">${[1,5,15].map(m=>`<option value="${m}" ${m*60000===liveSpan?"selected":""}>${m} min</option>`).join("")}</select></label>`;
  const project=document.getElementById("project-select");
  const name=PROJECT?(project.disabled?decodeURIComponent(PROJECT):project.selectedOptions[0]?.textContent):model.roadmap.title;
  return `<div class="live-title"><div><div class="overline">${icon("graph",13)}${esc(name||"Swarm")}</div><h1>Swarm live</h1></div><div class="live-count"><b>${workers.length}</b><span>active runs</span></div>${status?schedulerControls(status):""}
    ${roster?`<div class="worker-roster" aria-label="Active workers">${roster}</div>`:""}</div><!--error-->
    <div class="live-board">${lane("queued")}${lane("running")}${lane("gate")}</div>
    <section class="live-timeline work-card">${workHeading("clock","Worker timeline",rangePicker)}
      <div class="strip-body" id="live-strip">${liveStrip(liveReview||{now,runs},liveOffset)}</div>
      <div class="strip-controls"><label for="live-scrub">Scrub time</label><input id="live-scrub" type="range" min="0" max="${liveSpan}" step="1000" value="${liveOffset}" aria-label="Scrub worker timeline"><button class="soft-btn" id="live-follow" ${liveReview?"":"disabled"}>Follow now</button></div></section>
    <div class="live-recent">${lane("done")}${lane("failed")}</div>`;
}
function updateLiveStrip(){
  const box=document.getElementById("live-strip");
  if(!box)return;
  const snapshot=liveReview||{now:liveClock(),runs:liveRuns()};
  const scroll=document.getElementById("strip-rows").scrollTop;
  box.innerHTML=liveStrip(snapshot,liveOffset);
  document.getElementById("strip-rows").scrollTop=scroll;
  document.getElementById("live-scrub").setAttribute("aria-valuetext",liveTime(snapshot.now-liveSpan+liveOffset)+" UTC");
  document.getElementById("live-follow").disabled=!liveReview;
}
document.addEventListener("change",e=>{
  if(e.target.id!=="live-span")return;
  liveSpan=Number(e.target.value)*60000;
  liveReview=null;liveOffset=liveSpan;
  render();
});
document.addEventListener("input",e=>{
  if(e.target.id!=="live-scrub")return;
  liveOffset=Number(e.target.value);
  if(liveOffset===liveSpan)liveReview=null;
  else liveReview??={now:liveClock(),runs:liveRuns()};
  updateLiveStrip();
});
document.addEventListener("click",e=>{
  if(e.target.closest("#live-follow")){liveReview=null;liveOffset=liveSpan;render()}
});
setInterval(()=>{
  if(!document.hidden&&readRoute()[0]==="live"&&!liveReview&&model.source==="daemon"&&!document.activeElement?.closest("#live-strip"))updateLiveStrip();
},1000);
function livePositions(main){
  const before=new Map();
  for(const el of main.querySelectorAll("[data-motion]")){
    const rect=el.getBoundingClientRect(),lane=el.parentElement.getBoundingClientRect();
    if(rect.top>=Math.min(innerHeight,lane.bottom)||rect.bottom<=Math.max(0,lane.top))continue;
    const pos={rect,state:el.dataset.outcome};
    before.set(el.dataset.motion,pos);
    if(el.dataset.runKey)before.set(hash("run",el.dataset.runKey),pos);
  }
  return before;
}
function moveLiveCards(main,before){
  if(matchMedia("(prefers-reduced-motion: reduce)").matches)return;
  for(const el of main.querySelectorAll("[data-motion]")){
    const from=before.get(el.dataset.motion)||before.get(hash("run",el.dataset.runKey));
    const to=el.getBoundingClientRect(),lane=el.parentElement.getBoundingClientRect();
    if(to.top>=Math.min(innerHeight,lane.bottom)||to.bottom<=Math.max(0,lane.top))continue;
    if(!from){el.animate([{opacity:.4},{opacity:1}],{duration:240});continue}
    const dx=from.rect.x-to.x,dy=from.rect.y-to.y;
    if(Math.abs(dx)+Math.abs(dy)<2)continue;
    if(from.state===el.dataset.outcome){
      el.animate([{transform:`translate(${dx}px,${dy}px)`},{transform:"none"}],{duration:320,easing:"ease-out"});
      continue;
    }
    // Move between independently scrolling lanes without clipping at their borders.
    const copy=el.cloneNode(true);
    copy.inert=true;copy.setAttribute("aria-hidden","true");copy.classList.add("moving-card");
    Object.assign(copy.style,{left:to.x+"px",top:to.y+"px",width:to.width+"px"});
    document.body.append(copy);
    const flight=copy.animate([{transform:`translate(${dx}px,${dy}px) scaleX(${from.rect.width/to.width})`,opacity:.7},{transform:"none",opacity:1}],{duration:360,easing:"ease-out"});
    flight.onfinish=flight.oncancel=()=>copy.remove();
    el.animate([{opacity:0},{opacity:0,offset:.85},{opacity:1}],{duration:360});
  }
}

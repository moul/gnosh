insightSections.push("overview","timeline");
Object.assign(sectionTitle,{overview:"Control room",timeline:"Timeline"});
Object.assign(sectionViews,{overview:()=>overviewView(),timeline:p=>timelineView(p)});
let controlMessage="",postingControl=false;
sectionLoaders.overview=async()=>{
  const path="/console/v1/autopilot/status";
  const [status,global]=await Promise.all([
    getJSON(path).catch(()=>({state:"unavailable"})),
    PROJECT?getJSON(path,{global:true}).catch(()=>null):null,
    model.source==="daemon"&&Promise.all([mxLoadAttempts(),mxLoadJournal(),PROJECT&&readProjectGraph()])
  ]);
  insight.data.overview={status,global,sig:mxSig(),graphRev:projectGraph?.rev};
};
sectionLoaders.timeline=async parts=>{
  if(model.source!=="daemon")return;
  await Promise.all([mxLoadJournal(),PROJECT&&readProjectGraph()]);
  const rev=Number(parts[1]);
  if(Number.isSafeInteger(rev)&&rev>0&&rev<mxJournal.entries[0]?.rev){
    const pinned=insight.aux.timeline;
    if(!pinned?.some(e=>e.rev===rev)){
      const b=await getJSON("/console/v1/history?"+new URLSearchParams({after:String(Math.max(0,rev-65)),limit:"129"}));
      insight.aux.timeline=b.entries||[];
    }
  }
  insight.data.timeline=[mxJournal.head,mxJournal.error,projectGraph?.rev];
};
function timelineEvents(){
  const rev=Number(readRoute()[1]),pinned=insight.aux.timeline;
  return model.source==="daemon"&&rev<mxJournal.entries[0]?.rev&&pinned?.some(e=>e.rev===rev)?pinned:workEvents();
}
function workHeading(ic,title,after=""){
  return `<div class="work-head"><h2>${icon(ic,17)}${esc(title)}</h2>${after}</div>`;
}
const quantity=n=>`<span class="quantity">${n}</span>`;
const dateLabel=at=>Number.isFinite(Date.parse(at))?new Intl.DateTimeFormat("en-GB",{day:"2-digit",month:"short",year:"numeric",timeZone:"UTC"}).format(new Date(at)):"";
function schedulerControls(status){
  const inherited=PROJECT&&["paused","draining"].includes(status.controls?.global?.mode);
  const resume=["paused","draining"].includes(status.state);
  const disabled=!status.control_enabled||inherited||!online||postingControl;
  const viewer=status.role==="viewer";
  const scopeLabel=PROJECT?"project":"swarm";
  return `<div class="control-wrap">${viewer?"":`<button id="autopilot-toggle" class="control-btn" aria-describedby="control-note" ${disabled?"disabled":""} data-intent="${resume?"resume":"pause"}">${icon(resume?"play":"pause",18)} ${resume?"Resume":"Pause"} ${scopeLabel}</button>`}
    ${status.role==="admin"&&status.control_enabled?`<button class="control-btn" data-intent="step" ${disabled||status.state==="step"?"disabled":""}>Step ${scopeLabel}</button>`:""}
    <small id="control-note" role="status" ${viewer?'class="readonly-badge"':""}>${esc(viewer?"read-only":controlMessage||(!status.control_enabled?"Read-only control":inherited?"Paused across projects":"Project control"))}</small></div>`;
}
function runStatus(running){
  const status=offline?{state:"demo"}:insight.data.overview?.status||{};
  const stale=!offline&&!online;
  const demo=status.state==="demo";
  const modes={running:"Running",paused:"Paused",draining:"Draining",step:"Single step"};
  const globalMode=status.controls?.global?.mode;
  const title=stale?"Reconnecting":modes[status.state]||(demo?(running?"Running":"Idle"):"State unknown");
  const caption=stale?"Showing the last received snapshot":demo?"Demonstration scheduler":
    globalMode?`Swarm ${modes[globalMode]?.toLowerCase()||globalMode} · Project ${modes[status.controls["project/"+PROJECT]?.mode||"running"]?.toLowerCase()}`:
    status.reason||"Scheduler state unreported";
  const events=workEvents(),last=Date.parse(events.at(-1)?.at);
  const bins=Array(32).fill(0);
  for(let i=events.length-1;i>=0;i--){
    const age=last-Date.parse(events[i].at);
    if(age>=16*60000)break;
    if(age>=0)bins[31-Math.floor(age/30000)]++;
  }
  const max=Math.max(1,...bins);
  const bars=bins.map((n,i)=>`<rect x="${i*5}" y="${29-25*n/max}" width="3" height="${1+25*n/max}" rx="1"/>`).join("");
  return `<section class="status-banner"><div class="status-main"><div class="status-symbol">${icon(title==="Paused"?"pause":running?"pulse":"signal",29)}</div><div><div class="banner-label">Swarm status</div><strong>${esc(title)}</strong><small>${esc(caption)}</small></div></div>
    ${events.length?`<div class="activity-signal"><svg viewBox="0 0 160 32" aria-label="Events per 30 seconds">${bars}</svg><small>Event activity · 16 min</small></div>`:""}
    ${schedulerControls(status)}</section>`;
}
document.addEventListener("click",async e=>{
  const button=e.target.closest("button[data-intent],button[data-decision],button[data-retry-run]");
  const status=insight.data[readRoute()[0]]?.status||insight.data.overview?.status;
  if(!button||button.disabled||postingControl||offline||!online||status?.role==="viewer"||!status?.control_enabled)return;
  let path=button.dataset.path||apiURL("/console/v1/autopilot/control"),body=button.hasAttribute("data-retry-run")?{}:{action:button.dataset.intent};
  if(button.dataset.decision){
    const message=window.prompt(button.dataset.decision==="done"?"Completion note (optional)":"Review comment");
    if(message===null)return;
    if(button.dataset.decision!=="done"&&!message.trim()){
      controlMessage="Enter a comment for the gate decision.";render();return;
    }
    path=button.dataset.path;
    body={message};
  }
  postingControl=true;button.disabled=true;
  try{
    const r=await fetch(path,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body),signal:AbortSignal.timeout(6000)});
    controlMessage=r.ok?"":(await r.json()).error||"Control unavailable";
  }catch{controlMessage="Control unavailable"}
  finally{postingControl=false;await refreshInsight();render()}
});
function goalCard(){
  const {goals,roadmap}=workIndex(),done=goals.filter(g=>g.state==="done").length;
  return `<section class="work-card goals-card">${workHeading("roadmap","Goal progress",outlineLink(roadmap.href,"Explore graph"))}
    <div class="goal-summary"><div><strong>${esc(roadmap.title)}</strong><small>${done} of ${count(goals.length,"goal")} complete</small></div><b>${goals.length?Math.round(done/goals.length*100)+"%":"—"}</b></div>
    <div class="goal-meter" aria-hidden="true"><i style="width:${goals.length?100*done/goals.length:0}%"></i></div>
    <div class="map-preview">${graphMini()}</div></section>`;
}
function runningCard(pairs){
  const w=workIndex(),rows=pairs.slice(0,3).map(({m,run})=>{
    const f=w.nodes.get(frameHref(m.id,run.frame));
    const a=(w.outgoing.get(f?.href)||[]).map(e=>w.nodes.get(e.to)).find(n=>n.a?.run_key===run.id);
    const log=m.events.filter(e=>e.kind==="run.log"&&e.run===run.id).at(-1);
    const detail=run.state==="waiting"?"Needs input":log?.text||a?.owner||run.session||"Starting session";
    return `<a class="work-row" href="${esc(hash("run",run.id))}"><i class="live-dot"></i><div><strong>${esc(f?.title||run.frame)}</strong><small>${esc(detail)}</small></div><time>${Number.isFinite(a?.duration)?fmtSeconds(a.duration):"—"}</time></a>`;
  }).join("");
  return `<section class="work-card running-card">${workHeading("pulse","Running now",quantity(pairs.length))}${rows||empty("No work running.")}${pairs.length>3?outlineLink(hash("fleet"),"All active sessions"):""}</section>`;
}
function gateCard(){
  const {status,global}=insight.data.overview||{};
  const live=model.source==="daemon";
  const waiting=live?status?.waiting_on_human:decisions().map(({m,d})=>({
    mission:m.id,id:d.id,prompt:d.title,kind:"Checkpoint",href:evidenceHref(m.id,d.frame,d.id)
  }));
  const others=(global?.waiting_on_human||[]).filter(h=>h.project!==PROJECT);
  function rows(list){
    return list.map(h=>{
      const graph=frameHref(h.mission,h.id);
      const href=h.href||(h.project&&h.project!==PROJECT?"/p/"+encodeURIComponent(h.project)+"/"+graph:graph);
      const mission=(!h.project||h.project===PROJECT)?model.missions.get(h.mission):null;
      const title=gateTitle(h.prompt,h.id,mission,h.mission);
      const link=`<a class="gate-row" href="${esc(href)}"><div><strong>${esc(title)}</strong><small>${esc([h.project,h.mission,h.kind].filter(Boolean).join(" · "))}</small></div>${icon("chevron",16)}</a>`;
      if(status?.role!=="admin"||!status.control_enabled)return link;
      const base=h.project?"/console/v1/p/"+encodeURIComponent(h.project)+"/":apiURL("/console/v1/");
      const node=[h.mission,...h.id.split("/")].map(encodeURIComponent).join("/");
      const actions=h.kind==="gate"?["approve","reject"]:h.kind==="human"?["done"]:[];
      const buttons=actions.map(action=>{
        const path=base+h.kind+"/"+action+"/"+node;
        const label={approve:"Approve",reject:"Reject",done:"Mark done"}[action];
        return `<button class="secondary small" data-decision="${action}" data-path="${esc(path)}" ${!online||postingControl?"disabled":""}>${label}</button>`;
      }).join("");
      return link+(buttons?`<div class="decision-actions" role="group" aria-label="${esc(h.mission+"/"+h.id)}">${buttons}</div>`:"");
    }).join("");
  }
  const more=(list,label)=>list.length?`<details class="queue-more" data-queue="${esc(label)}"><summary>${esc(label)} (${list.length})</summary>${rows(list)}</details>`:"";
  return `<section class="work-card gates-card">${workHeading("question","Needs a human",quantity(waiting?.length??"—"))}
    ${rows((waiting||[]).slice(0,2))||empty(waiting?"No open checkpoints.":"Human queue unavailable.")}
    ${more((waiting||[]).slice(2),"More in this project")}${more(others,"In other projects")}</section>`;
}
function eventRows(events){
  return events.map(e=>{
    const f=eventFacts(e);
    return `<a class="event-row" href="${esc(hash("timeline",f.key))}"><time>${esc(stamp(f.at))}</time><span class="event-kind">${esc(f.kind)}</span><div><strong>${esc(f.title)}</strong><small>${esc(f.why)}${f.cause?" · "+esc(originLabel(f.cause)):""}</small></div>${icon("chevron",13)}</a>`;
  }).join("");
}
function tokenBudget(){
  const status=insight.data.overview?.status;
  if(!PROJECT||(!status?.limits&&!status?.usage_today))return "";
  const number=n=>n.toLocaleString("en-US");
  const limit=usage=>usage?(usage.tokens?number(usage.tokens):"Unlimited"):"n/a";
  const used=status.usage_today?number(status.usage_today.tokens??0):"n/a";
  return `<section class="work-card">${workHeading("metrics","Project tokens")}<div class="field-grid">
    <div><span class="field-label">Used today (UTC) / daily budget</span><strong>${used} / ${limit(status.limits?.per_day)}</strong></div>
    <div><span class="field-label">Per-mission budget</span><strong>${limit(status.limits?.per_mission)}</strong></div></div></section>`;
}
function overviewView(){
  if(PROJECT && !offline && !insight.data.overview){
    return hero("Control room","")+(insight.error.overview?"<!--error-->":loading("project status"));
  }
  const events=workEvents(),runs=activeRuns(),last=events.at(-1);
  return `<div class="page-title"><div><div class="overline">${icon("overview",13)} ${esc(PROJECT||model.roadmap.id||"Swarm programme")}</div><h1>Control room</h1></div><span class="page-date">${esc(dateLabel(last?.at))}${last?.at?" · UTC":""}</span></div>
    ${runStatus(runs.length)}<div class="home-grid">${goalCard()}<div class="queue-column">${runningCard(runs)}${gateCard()}</div></div>${tokenBudget()}
    <section class="work-card recent-card">${workHeading("history","Recent events",outlineLink(hash("timeline"),"Timeline"))}${eventRows(events.slice(-3).reverse())||empty(mxJournal.error?"Journal unavailable.":"No events recorded.")}</section>`;
}
function timelineElements(events,idx){
  const f=eventFacts(events[idx]);
  const start=Math.max(0,Math.min(idx-2,events.length-5));
  return `<div class="moment"><div class="moment-stamp"><span>${esc(f.kind)}</span><time>${esc(dateLabel(f.at))} · ${esc(stamp(f.at))} UTC</time></div><h2>${esc(f.title)}</h2><p>${esc(f.why)}</p>${originLink(f.cause,f.key)}${f.run&&f.cause?.node!=="attempt/"+f.run?outlineLink(hash("run",f.run),"Open run"):""}${outlineLink(f.href,"Open in graph")}</div>
    <div class="near-events">${events.slice(start,start+5).map((e,i)=>{
      const x=eventFacts(e);
      return `<a href="${esc(hash("timeline",x.key))}" ${idx===start+i?'aria-current="step"':""}><time>${esc(stamp(x.at))}</time><span>${esc(x.title)}</span><small>#${esc(x.key)}</small></a>`;
    }).join("")}</div>`;
}
let displayedEvents=[];
function timelineView(parts){
  const events=timelineEvents(),last=events.at(-1);
  displayedEvents=events;
  const head=`<div class="page-title"><div><div class="overline">${icon("clock",13)} Journal</div><h1>Timeline</h1></div>${parts[1]?outlineLink(hash("timeline"),"Follow latest"):'<span class="page-date">Following latest</span>'}</div>`;
  if(!last)return head+empty(mxJournal.error?"Journal unavailable.":"No events recorded.");
  const idx=parts[1]?events.findIndex(e=>String(e.rev||e.seq)===parts[1]):events.length-1;
  if(idx<0)return head+empty("This event is outside the loaded journal.");
  const times=events.map(e=>Date.parse(e.at));
  const first=Math.min(...times),span=Math.max(1,Math.max(...times)-first);
  const ticks=Array(80).fill(0);
  for(const at of times)ticks[Math.max(0,Math.min(79,Math.floor(80*(at-first)/span)))]++;
  const peak=Math.max(1,...ticks);
  const bins=ticks.map((v,i)=>`<rect x="${i*5}" y="${27-24*v/peak}" width="3" height="${1+24*v/peak}" rx="1"/>`).join("");
  return head+`<section class="work-card timeline-card">${workHeading("history","Event sequence",quantity(events.length))}
    <div class="time-control"><div class="time-label"><time id="time-date">${esc(dateLabel(events[idx].at))} · UTC</time><b id="time-index">Event ${idx+1} / ${events.length}</b></div>
    <svg viewBox="0 0 400 30" preserveAspectRatio="none" aria-label="Events by time">${bins}</svg>
    <input id="time-scrub" type="range" min="0" max="${events.length-1}" value="${idx}" aria-label="Scrub event sequence" aria-valuetext="${esc(stamp(events[idx].at))}">
    <div class="time-label"><time>${esc(stamp(events[0].at))}</time><div><button data-time="-1" aria-label="Previous event" ${idx===0?"disabled":""}>←</button><button data-time="1" aria-label="Next event" ${idx===events.length-1?"disabled":""}>→</button></div><time>${esc(stamp(last.at))}</time></div></div>
    <div id="moment">${timelineElements(events,idx)}</div></section>`;
}
// Keep the range element under the finger while updating the deep link.
document.addEventListener("input",e=>{
  if(e.target.id!=="time-scrub")return;
  const events=displayedEvents;
  const idx=Number(e.target.value);
  const item=events[idx];
  history.replaceState(null,"",hash("timeline",String(item.rev||item.seq)));
  document.getElementById("moment").innerHTML=timelineElements(events,idx);
  document.getElementById("time-index").textContent=`Event ${idx+1} / ${events.length}`;
  document.getElementById("time-date").textContent=dateLabel(item.at)+" · UTC";
  e.target.setAttribute("aria-valuetext",stamp(item.at));
  document.querySelector('[data-time="-1"]').disabled=idx===0;
  document.querySelector('[data-time="1"]').disabled=idx===events.length-1;
  const follow=document.querySelector(".page-title .page-date");
  if(follow)follow.outerHTML=outlineLink(hash("timeline"),"Follow latest");
});
document.addEventListener("keydown",e=>{
  if(e.target.id!=="time-scrub"||!["ArrowLeft","ArrowRight"].includes(e.key))return;
  e.preventDefault();
  document.querySelector(e.key==="ArrowLeft"?'[data-time="-1"]':'[data-time="1"]').click();
});
document.addEventListener("click",e=>{
  const b=e.target.closest("[data-time]");
  if(!b)return;
  const events=displayedEvents,key=readRoute()[1];
  const idx=key?events.findIndex(e=>String(e.rev||e.seq)===key):events.length-1;
  const next=events[idx+Number(b.dataset.time)];
  if(next)location.hash=hash("timeline",String(next.rev||next.seq));
});

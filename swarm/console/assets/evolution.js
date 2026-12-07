// ---------------------------------------------------------------- Evolution
// The self-improvement loop of a project, read from GET /console/v1/evolution:
//   #/evolution   the loop drawn live (proposed, run, gate, review, integrated
//                 or rejected, promoted), its figures, the charter and the
//                 prompts, the missions, the screenshots, the scoreboard per
//                 version and the event timeline. The owner (role admin) adds
//                 a prompt and promotes the integration tip.
// It is the first entry of the sidebar, and the default page of a project
// whose loop is on. It refreshes with the other live views (refreshInsight).
insightSections.push("evolution");
sectionTitle.evolution="Evolution";
sectionViews.evolution=()=>evolutionView();
const evoUI={draft:"",promptMsg:"",promoteMsg:"",busy:false,shots:new Map()};
const evoStages=[["proposed","Proposed"],["run","Run"],["gate","Gate"],["review","Review"],["integrated","Integrated or rejected"],["promoted","Promoted"]];
sectionLoaders.evolution=async()=>{
  const [ev,status]=await Promise.all([getJSON("/console/v1/evolution"),getJSON("/console/v1/autopilot/status").catch(()=>null)]);
  insight.data.evolution=ev;
  // Same rule as the other owner controls: the proxy identity resolves to admin.
  insight.aux.evolution={admin:status?.role==="admin"};
  for(const p of ev.screens||[]){evoShot(p.before);evoShot(p.after)}
};
// The page CSP allows data: images only, so a screenshot is fetched and inlined.
function evoShot(name){
  if(!name||evoUI.shots.has(name))return;
  evoUI.shots.set(name,"");
  fetch(apiURL("/console/v1/evolution/screens/"+encodeURIComponent(name)),{cache:"no-store",signal:AbortSignal.timeout(10000)})
    .then(r=>{if(!r.ok)throw Error("HTTP "+r.status);return r.blob()})
    .then(b=>new Promise((resolve,reject)=>{const f=new FileReader();f.onload=()=>resolve(f.result);f.onerror=reject;f.readAsDataURL(b)}))
    .then(url=>{evoUI.shots.set(name,typeof url==="string"&&url.startsWith("data:image/")?url:"!");if(readRoute()[0]==="evolution")renderSoon()})
    .catch(()=>{evoUI.shots.set(name,"!");if(readRoute()[0]==="evolution")renderSoon()});
}
const evoShort=c=>String(c??"").slice(0,12);
const evoKnown=at=>Number.isFinite(Date.parse(at))&&new Date(at).getUTCFullYear()>=2000;
const evoWhen=at=>evoKnown(at)?`${dateLabel(at)} ${stamp(at)} UTC`:"";
const evoAdmin=()=>!offline&&online&&insight.aux.evolution?.admin===true;
function evoStageOf(type){
  const t=String(type??"").replace(/^loop\./,"");
  return t==="rejected"?"integrated":evoStages.some(s=>s[0]===t)?t:"";
}
// evoSentence writes one loop event as plain text; the caller escapes it.
function evoSentence(s,titles){
  const title=s.title||titles.get(s.mission);
  const who=s.mission?`mission ${s.mission}${title?` ("${title}")`:""}`:"a mission";
  const Who=who.charAt(0).toUpperCase()+who.slice(1);
  const tokens=s.tokens?` (${s.tokens} tokens)`:"";
  switch(s.type){
    case "loop.round":return `Round ${s.round||"?"} started.`;
    case "loop.proposed":return `${Who} was proposed in round ${s.round||"?"}${s.why?" because "+s.why.replace(/[.\s]+$/,""):""}.`;
    case "loop.run":return `${Who} was run${tokens}.`;
    case "loop.gate":return `${Who} ${s.pass===true?"passed":s.pass===false?"failed":"went through"} the gate.`;
    case "loop.review":return `${Who} was reviewed${s.pass===true?": accept":s.pass===false?": reject":""}${tokens}.`;
    case "loop.integrated":return `${Who} was integrated as commit ${evoShort(s.commit)||"unknown"}.`;
    case "loop.rejected":return `${Who} was rejected${s.reason?": "+s.reason.replace(/[.\s]+$/,""):""}.`;
    case "loop.promoted":return `Version ${s.version||"unnamed"} was promoted at commit ${evoShort(s.commit)||"unknown"}.`;
    case "loop.screenshots":return `Before and after screenshots were taken for ${who}.`;
    default:return `${s.type||"An event"} was recorded.`;
  }
}
function evoNextVersion(ev){
  if(ev.tip_version&&ev.tip_version!==ev.promoted)return ev.tip_version;
  const m=/^(.*?)(\d+)$/.exec(ev.promoted||"");
  return m?m[1]+(Number(m[2])+1):"v1";
}
function evoLoop(ev){
  const steps=ev.timeline||[],c=ev.counters||{};
  const n=type=>steps.filter(s=>s.type===type).length;
  const latestStep=[...steps].reverse().find(s=>evoStageOf(s.type));
  const latest=latestStep?evoStageOf(latestStep.type):"";
  const figure={proposed:[n("loop.proposed"),"missions"],run:[n("loop.run"),"runs"],gate:[n("loop.gate"),`${c.gate_passes||0} passed`],
    review:[n("loop.review"),"reviews"],integrated:[`${c.accepted||0} / ${c.rejected||0}`,"integrated / rejected"],promoted:[n("loop.promoted"),ev.promoted?"now "+ev.promoted:"none yet"]};
  const items=evoStages.map(([key,label])=>`<li class="evo-stage${key===latest?" latest":""}"${key===latest?' aria-current="step"':""}><strong>${esc(figure[key][0])}</strong><span>${esc(label)}</span><small>${esc(figure[key][1])}</small></li>`).join("");
  const titles=new Map((ev.missions||[]).map(m=>[m.id,m.title]));
  const last=steps.at(-1);
  const sentence=last?`<p class="evo-latest" role="status">${icon("pulse",15)}<span>${esc(evoSentence(last,titles))}</span>${evoKnown(last.at)?`<time title="${esc(last.at)}">${esc(agoText(last.at))}</time>`:""}</p>`:empty("No loop event yet: start a round with swarm-selfloop.");
  return `<section class="panel">${panelHead("loop","The loop",`<span class="muted">${esc(count(c.rounds||0,"round"))}</span>`)}<ol class="evo-loop" aria-label="Loop stages">${items}</ol>${sentence}</section>`;
}
function evoFigures(ev){
  const c=ev.counters||{};
  const rate=c.gate_runs?Math.round(100*(c.gate_passes||0)/c.gate_runs)+"%":"n/a";
  const per=c.accepted?String(Math.round(c.tokens_per_accepted||0)):"n/a";
  const tiles=[[c.rounds||0,"Rounds"],[c.proposed||0,"Proposed"],[c.accepted||0,"Accepted"],[c.rejected||0,"Rejected"],[rate,"Gate pass rate"],[per,"Tokens per accepted commit"]];
  return `<div class="stats six">${tiles.map(([v,l])=>`<div class="stat plain"><div><strong>${esc(v)}</strong><span>${esc(l)}</span></div></div>`).join("")}</div>`;
}
function evoCandidate(ev){
  const admin=evoAdmin(),ahead=ev.tip&&ev.tip!==ev.promoted_commit;
  let body;
  if(!ev.tip)body=empty("No deploy candidate yet: a mission the review accepts is integrated and becomes the tip.");
  else body=`<dl class="evo-facts"><dt>Tip</dt><dd><code>${esc(evoShort(ev.tip))}</code> ${ev.tip_version?`version <code>${esc(ev.tip_version)}</code>`:`<span class="muted">no version yet</span>`}</dd>
    <dt>Promoted</dt><dd>${ev.promoted?`<code>${esc(ev.promoted)}</code> at <code>${esc(evoShort(ev.promoted_commit))}</code>`:`<span class="muted">nothing promoted yet</span>`}</dd></dl>
    <p class="muted evo-pad">${esc(ahead?"The tip is ahead of the promoted version.":"The tip is the promoted version.")}</p>`;
  const button=admin&&ahead?`<button type="button" class="control-btn" data-evo="promote" ${evoUI.busy?"disabled":""}>${icon("flag",16)}Promote the tip</button>`:"";
  const msg=evoUI.promoteMsg?`<p class="evo-msg" role="status">${esc(evoUI.promoteMsg)}</p>`:"";
  return `<section class="panel">${panelHead("git","Deploy candidate")}${body}${button||msg?`<div class="evo-actions">${button}${msg}</div>`:""}</section>`;
}
function evoDirective(d){
  const by=[d.author?"by "+d.author:"",evoWhen(d.at)].filter(Boolean).join(", ");
  return `<blockquote class="evo-directive"><p>${esc(d.text)}</p>${by?`<footer>${esc(by)}</footer>`:""}</blockquote>`;
}
function evoDirectives(ev){
  const d=ev.directives||{},prompts=[...(d.prompts||[])].reverse(),admin=evoAdmin();
  const charter=d.charter?evoDirective(d.charter):empty("No charter yet: set one through the directives route with kind charter, and the proposer will follow it.");
  const list=prompts.length?prompts.map(evoDirective).join(""):empty(admin?"No prompt yet: add one below to steer the next round.":"No prompt yet: the owner adds prompts here to steer the next round.");
  const box=admin?`<div class="evo-prompt-box"><label for="evo-prompt">Add a prompt</label><textarea id="evo-prompt" rows="3" maxlength="4000" placeholder="What should the next rounds work on?">${esc(evoUI.draft)}</textarea>
    <div class="evo-actions"><button type="button" class="control-btn" data-evo="prompt" ${evoUI.busy?"disabled":""}>${icon("plus",16)}Add the prompt</button>${evoUI.promptMsg?`<p class="evo-msg" role="status">${esc(evoUI.promptMsg)}</p>`:""}</div></div>`:"";
  return `<section class="panel">${panelHead("book","Charter")}<div class="evo-pad">${charter}</div></section>
    <section class="panel">${panelHead("prompt","Prompts",`<span class="count-pill">${prompts.length}</span>`)}<div class="evo-pad">${list}${box}</div></section>`;
}
function evoMissions(ev){
  const list=[...(ev.missions||[])].reverse();
  if(!list.length)return `<section class="panel">${panelHead("mission","Missions")}${empty("No missions yet: start a round with swarm-selfloop.")}</section>`;
  const chip=s=>`<span class="chip ${s==="integrated"?"done":s==="rejected"?"failed":"active"}">${esc(s||"unknown")}</span>`;
  const rows=list.map(m=>`<tr class="kb-row"><td><code>${esc(m.id)}</code></td><td>${esc(m.title)}</td><td>${m.caused_by?`<code>${esc(m.caused_by.node)}</code> <span class="muted">event ${esc(m.caused_by.event)}</span>`:`<span class="muted">n/a</span>`}</td><td>${esc(m.why||"")}</td><td>${chip(m.stage)}</td><td>${m.commit?`<code>${esc(evoShort(m.commit))}</code>`:m.reason?esc(m.reason):`<span class="muted">pending</span>`}</td><td>${esc(m.tokens||0)}</td><td>${m.diffstat?`<code>${esc(m.diffstat)}</code>`:""}</td></tr>`).join("");
  return `<section class="panel">${panelHead("mission","Missions",`<span class="count-pill">${list.length}</span>`)}<div class="table-wrap"><table class="data"><thead><tr><th>ID</th><th>Title</th><th>Cause</th><th>Why</th><th>Stage</th><th>Commit or reason</th><th>Tokens</th><th>Diffstat</th></tr></thead><tbody>${rows}</tbody></table></div></section>`;
}
function evoImage(name,label){
  if(!name)return `<figure class="evo-shot"><div class="evo-shot-none">Not captured</div><figcaption>${esc(label)}</figcaption></figure>`;
  const url=evoUI.shots.get(name);
  const inner=url&&url!=="!"?`<img src="${esc(url)}" alt="${esc(label+": "+name)}" loading="lazy">`:`<div class="evo-shot-none">${url==="!"?"Screenshot unavailable":"Loading…"}</div>`;
  return `<figure class="evo-shot">${inner}<figcaption>${esc(label)} <code>${esc(name)}</code></figcaption></figure>`;
}
function evoScreens(ev){
  const pairs=[...(ev.screens||[])].reverse();
  const body=pairs.length?pairs.map(p=>`<div class="evo-pair"><p class="muted">${esc([p.round?"Round "+p.round:"",p.mission?"mission "+p.mission:"",evoWhen(p.at)].filter(Boolean).join(", "))}</p><div class="evo-pair-grid">${evoImage(p.before,"Before")}${evoImage(p.after,"After")}</div></div>`).join(""):empty("No screenshots yet: run swarm-selfloop with a chromium path to capture before and after pairs.");
  return `<section class="panel">${panelHead("eye","Before and after")}<div class="evo-pad">${body}</div></section>`;
}
function evoScoreboard(ev){
  const rows=ev.scoreboard||[];
  const body=rows.length?`<div class="table-wrap"><table class="data"><thead><tr><th>Version</th><th>Accepted</th><th>Rejected</th><th>Tokens</th></tr></thead><tbody>${rows.map(r=>`<tr class="kb-row"><td><code>${esc(r.version)}</code>${r.version===ev.promoted?` <span class="chip done">promoted</span>`:""}</td><td>${esc(r.accepted)}</td><td>${esc(r.rejected)}</td><td>${esc(r.tokens)}</td></tr>`).join("")}</tbody></table></div>`:empty("No version scored yet: integrated and rejected missions are counted here once a round finishes.");
  return `<section class="panel">${panelHead("metrics","Scoreboard per version")}${body}</section>`;
}
function evoTimeline(ev){
  const steps=[...(ev.timeline||[])].reverse(),titles=new Map((ev.missions||[]).map(m=>[m.id,m.title]));
  const body=steps.length?`<ol class="evo-timeline" id="evo-timeline" data-keep-scroll>${steps.map(s=>`<li><time title="${esc(s.at)}">${esc(evoWhen(s.at)||"time unknown")}</time><span class="evo-type">${esc(String(s.type||"").replace(/^loop\./,""))}</span><span>${esc(evoSentence(s,titles))}${s.why&&s.type!=="loop.proposed"?` <span class="muted">${esc(s.why)}</span>`:""}${s.caused_by?` <span class="muted">after <code>${esc(s.caused_by.node)}</code></span>`:""}</span><code>rev ${esc(s.rev)}</code></li>`).join("")}</ol>`:empty("No loop event yet: start a round with swarm-selfloop.");
  return `<section class="panel">${panelHead("history","Event timeline",`<span class="count-pill">${steps.length}</span>`)}${body}</section>`;
}
function evolutionView(){
  const ev=insight.data.evolution;
  const head=hero("Evolution","The project improves itself in rounds: a proposer reads the charter and the prompts, each mission is run, gated, reviewed, then integrated or rejected, and the owner promotes the tip.")+"<!--error-->";
  if(!ev)return head+(insight.error.evolution?empty("The evolution journal is unavailable: run the console against a Swarm daemon to see the loop."):loading("the loop"));
  const off=ev.on?"":`<p class="notice">${icon("question",16)} ${esc("The loop is off for this project: set a charter or start a round with swarm-selfloop to turn it on.")}</p>`;
  return head+off+evoLoop(ev)+evoFigures(ev)+`<div class="two">${evoCandidate(ev)}${evoScoreboard(ev)}</div>`+evoDirectives(ev)+evoMissions(ev)+evoScreens(ev)+evoTimeline(ev);
}
async function evoPost(path,body){
  const r=await fetch(apiURL(path),{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body),signal:AbortSignal.timeout(10000)});
  const text=await r.text().catch(()=>"");
  let reason=text.trim();
  try{const j=JSON.parse(text);reason=j.error||j.reason||reason}catch{}
  return {ok:r.ok,status:r.status,reason:reason||"HTTP "+r.status};
}
async function evoAction(kind){
  const ev=insight.data.evolution;
  if(!ev||evoUI.busy||!evoAdmin())return;
  if(kind==="prompt"){
    const text=evoUI.draft.trim();
    if(!text){evoUI.promptMsg="Write the prompt first.";render();return}
    evoUI.busy=true;render();
    try{
      const r=await evoPost("/console/v1/directives",{kind:"prompt",text});
      if(r.ok){evoUI.draft="";evoUI.promptMsg="Prompt added: the next round reads it."}
      else evoUI.promptMsg="The prompt was refused: "+r.reason;
    }catch{evoUI.promptMsg="The prompt could not be sent: the console is unreachable."}
  }else if(kind==="promote"){
    if(!ev.tip)return;
    const version=window.prompt(`Version name for the tip ${evoShort(ev.tip)}`,evoNextVersion(ev));
    if(version===null)return;
    if(!version.trim()){evoUI.promoteMsg="Enter a version name to promote the tip.";render();return}
    evoUI.busy=true;render();
    try{
      const r=await evoPost("/console/v1/evolution/promote",{commit:ev.tip,version:version.trim()});
      evoUI.promoteMsg=r.ok?`Promoted ${evoShort(ev.tip)} as ${version.trim()}.`:`Promotion refused (${r.status}): ${r.reason}`;
    }catch{evoUI.promoteMsg="The promotion could not be sent: the console is unreachable."}
  }
  evoUI.busy=false;
  await refreshInsight();
  render();
}
document.addEventListener("click",e=>{
  const b=e.target.closest("button[data-evo]");
  if(!b||b.disabled)return;
  e.preventDefault();
  evoAction(b.dataset.evo);
});
document.addEventListener("input",e=>{if(e.target.id==="evo-prompt")evoUI.draft=e.target.value});
// A project whose loop is on opens on Evolution; otherwise the old default stays.
// Deferred so that client.js has declared offline before this reads it.
setTimeout(async()=>{
  const bare=()=>!location.hash||location.hash==="#"||location.hash==="#/";
  if(offline||!bare())return;
  try{
    const ev=await getJSON("/console/v1/evolution");
    if(ev?.on&&bare())location.replace(hash("evolution"));
  }catch{}
},0);

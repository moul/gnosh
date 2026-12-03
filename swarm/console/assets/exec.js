// Entity pages, all cross-linked:
//   #/todo/<mission>/<action id...>  the execution detail of one todo: state,
//        retry policy, attempts with their full output (GET /console/v1/exec/..)
//   #/worker, #/worker/<w>           workers and the attempts each one ran
//   #/session, #/session/<id>        sessions: attempts, mem stack, log lines
//   #/attempts/<mission>             every attempt of a mission
// Attempts come from GET /console/v1/attempts, oldest first.
insightSections.push("todo","worker","session","attempts");
Object.assign(sectionTitle,{todo:"Todo",worker:"Workers",session:"Sessions",attempts:"Attempts"});
Object.assign(sectionViews,{todo:p=>todoView(p),worker:p=>workerView(p),session:p=>sessionView(p),attempts:p=>attemptsView(p)});
const execRoute=parts=>({mission:parts[1]||"",action:parts.slice(2).join("/")});
sectionLoaders.todo=async parts=>{
  const r=execRoute(parts);
  if(!r.mission||!r.action)return;
  const body=await getJSON(`/console/v1/exec/${encodeURIComponent(r.mission)}/${r.action.split("/").map(encodeURIComponent).join("/")}`);
  insight.data.todo={key:r.mission+"/"+r.action,body};
};
const attemptsQuery=q=>getJSON("/console/v1/attempts?"+new URLSearchParams(q));
sectionLoaders.worker=async parts=>{
  const w=parts[1]||"";
  insight.data.worker={key:w,body:await attemptsQuery(w?{worker:w,limit:"500"}:{limit:"1000"})};
};
sectionLoaders.session=async parts=>{
  const id=parts[1]||"";
  if(!id){insight.data.session={key:"",body:await attemptsQuery({limit:"1000"})};return}
  const [body,logs]=await Promise.all([attemptsQuery({session:id,limit:"500"}),getJSON("/console/v1/logs?"+new URLSearchParams({session:id,limit:"200"})).catch(()=>({entries:[]}))]);
  insight.data.session={key:id,body,logs:logs.entries||[]};
};
sectionLoaders.attempts=async parts=>{
  const m=parts[1]||"";
  // insight.data.attempts belongs to graphs.js (all attempts); this page keeps its own.
  insight.aux.attempts={key:m,body:await attemptsQuery(m?{mission:m,limit:"1000"}:{limit:"1000"})};
};

// ---------------------------------------------------------------- shared bits
const openOutcome=o=>o==="running"||o==="waiting";
const outcomeLook={waiting:["waiting","wait","Needs input"],running:["active","active","Running"],succeeded:["done","check","Success"],failed:["failed","drop","Failure"],cancelled:["dropped","drop","Cancelled"],timed_out:["blocked","wait","Timed out"]};
function outcomeChip(o){
  const [cls,ic,label]=outcomeLook[o]||["unknown","open",o||"unknown"];
  return `<span class="chip ${cls}">${icon(ic,13)}${esc(label)}</span>`;
}
const serverNow=()=>Date.now()+insight.skew;
const attemptEnd=a=>a.ended_at?Date.parse(a.ended_at):serverNow();
const attemptSeconds=a=>a.ended_at?(a.duration_seconds??(Date.parse(a.ended_at)-Date.parse(a.started_at))/1000):(serverNow()-Date.parse(a.started_at))/1000;
// Live values: [data-since] counts up from a start, [data-countdown] counts down to a time.
function liveDuration(a){
  return a.ended_at||!a.started_at?esc(fmtSeconds(attemptSeconds(a))):`<span data-since="${esc(a.started_at)}">${esc(fmtSeconds(attemptSeconds(a)))}</span>`;
}
function countdownText(at){
  const left=(Date.parse(at)-serverNow())/1000;
  return !Number.isFinite(left)?"n/a":left>0?"in "+fmtSeconds(left):"due now";
}
const countdown=at=>at?`<time class="countdown" data-countdown="${esc(at)}" title="${esc(at)}">${esc(countdownText(at))}</time>`:"";
setInterval(()=>{
  document.querySelectorAll("[data-countdown]").forEach(el=>el.textContent=countdownText(el.dataset.countdown));
  document.querySelectorAll("[data-since]").forEach(el=>el.textContent=fmtSeconds((serverNow()-Date.parse(el.dataset.since))/1000));
},1000);
const attemptKey=a=>`${a.mission}/${a.action}#${a.n}`;
const errorText=a=>[a.exit_code!==undefined&&a.exit_code!==null?`exit ${a.exit_code}`:"",a.error||""].filter(Boolean).join(" · ");
// attemptBar draws the attempts of one todo on a time axis, with the backoff
// gaps between them and the next retry if one is planned.
function attemptBar(attempts,next){
  if(!attempts.length)return "";
  const t0=Math.min(...attempts.map(a=>Date.parse(a.started_at))),nx=next?Date.parse(next):0;
  const t1=Math.max(t0+1000,...attempts.map(attemptEnd),nx||0);
  const W=800,H=54,L=8,R=8,x=t=>L+(t-t0)/(t1-t0)*(W-L-R);
  let marks="";
  attempts.forEach((a,i)=>{
    const s=x(Date.parse(a.started_at)),e=Math.max(s+3,x(attemptEnd(a)));
    if(i){const p=x(attemptEnd(attempts[i-1]));if(s-p>2)marks+=`<line class="ab-gap" x1="${p}" x2="${s}" y1="22" y2="22"><title>backoff ${esc(fmtSeconds((Date.parse(a.started_at)-attemptEnd(attempts[i-1]))/1000))}</title></line>`}
    marks+=`<a href="${esc(runPageHref(a))}"><rect class="ab ${esc(a.outcome)}" x="${s.toFixed(1)}" y="10" width="${(e-s).toFixed(1)}" height="24" rx="3"><title>attempt ${a.n}: ${esc(a.outcome)}, ${esc(fmtSeconds(attemptSeconds(a)))}</title></rect>`;
    if(e-s>26)marks+=`<text class="ab-label" x="${(s+4).toFixed(1)}" y="26">#${a.n}</text>`;
    marks+="</a>";
  });
  if(nx)marks+=`<line class="ab-next" x1="${x(nx)}" x2="${x(nx)}" y1="4" y2="40"><title>next attempt at ${esc(stamp(next))}</title></line><text class="ab-label" x="${Math.min(W-40,x(nx)+4)}" y="10">next</text>`;
  return `<figure class="attempt-bar"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Attempt timeline">${marks}<text class="ab-axis" x="${L}" y="${H-3}">${esc(stamp(new Date(t0).toISOString()))}</text><text class="ab-axis" x="${W-R}" y="${H-3}" text-anchor="end">${esc(stamp(new Date(t1).toISOString()))}</text></svg><figcaption class="legend">${["succeeded","failed","timed_out","cancelled","running","waiting"].map(o=>`<span><i class="ab-sw ${o}"></i>${esc(outcomeLook[o][2])}</span>`).join("")}<span><i class="ab-sw gap"></i>Backoff</span></figcaption></figure>`;
}
// attemptLanes draws attempts over time, one lane per group (mission, todo...).
function attemptLanes(attempts,laneOf,label){
  if(!attempts.length)return empty("No attempt yet.");
  const lanes=[...new Set(attempts.map(laneOf))].slice(0,14);
  const t0=Math.min(...attempts.map(a=>Date.parse(a.started_at))),t1=Math.max(t0+1000,...attempts.map(attemptEnd));
  const W=800,L=130,R=10,LH=22,H=lanes.length*LH+24,x=t=>L+(t-t0)/(t1-t0)*(W-L-R);
  const rows=lanes.map((ln,i)=>`<text class="ab-axis" x="${L-8}" y="${i*LH+15}" text-anchor="end">${esc(String(ln).slice(0,18))}</text><line class="lane" x1="${L}" x2="${W-R}" y1="${i*LH+LH}" y2="${i*LH+LH}"/>`).join("");
  const marks=attempts.filter(a=>lanes.includes(laneOf(a))).map(a=>{const i=lanes.indexOf(laneOf(a)),s=x(Date.parse(a.started_at)),e=Math.max(s+3,x(attemptEnd(a)));
    return `<a href="${esc(runPageHref(a))}"><rect class="ab ${esc(a.outcome)}" x="${s.toFixed(1)}" y="${i*LH+4}" width="${(e-s).toFixed(1)}" height="${LH-8}" rx="2"><title>${esc(a.mission)}/${esc(a.action)} attempt ${a.n}: ${esc(a.outcome)}, ${esc(fmtSeconds(attemptSeconds(a)))}</title></rect></a>`}).join("");
  return `<figure class="attempt-bar"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(label)}">${rows}${marks}<text class="ab-axis" x="${L}" y="${H-4}">${esc(stamp(new Date(t0).toISOString()))}</text><text class="ab-axis" x="${W-R}" y="${H-4}" text-anchor="end">${esc(stamp(new Date(t1).toISOString()))}</text></svg></figure>`;
}
// attemptTable lists attempts newest first, each linking to its todo page.
function attemptTable(attempts,cols={}){
  if(!attempts.length)return empty("No attempt recorded.");
  const rows=attempts.slice().reverse().slice(0,300).map(a=>`<tr class="kb-row">${cols.todo===false?"":`<td>${todoLink(a.mission,a.action,`<code>${esc(a.mission)}/${esc(a.action)}</code>`)}</td>`}<td>${runPageLink(a,"Run "+a.n)}</td><td><time title="${esc(a.started_at)}">${esc(stamp(a.started_at))}</time></td><td>${liveDuration(a)}</td>${cols.worker===false?"":`<td>${workerLinkTo(a.worker)}</td>`}${cols.session===false?"":`<td>${sessionLinkTo(a.session)}</td>`}<td>${outcomeChip(a.outcome)}</td><td class="wrap">${esc(errorText(a))}</td></tr>`).join("");
  return `<div class="table-wrap"><table class="attempt-table"><thead><tr>${cols.todo===false?"":"<th>Todo</th>"}<th>Attempt</th><th>Start</th><th>Duration</th>${cols.worker===false?"":"<th>Worker</th>"}${cols.session===false?"":"<th>Session</th>"}<th>Outcome</th><th>Exit or error</th></tr></thead><tbody>${rows}</tbody></table></div>`;
}
function attemptStats(attempts){
  const done=attempts.filter(a=>!openOutcome(a.outcome)),ok=done.filter(a=>a.outcome==="succeeded").length;
  return {count:attempts.length,ok,done:done.length,rate:done.length?Math.round(ok/done.length*100)+" %":"n/a",busy:attempts.reduce((s,a)=>s+Math.max(0,attemptSeconds(a)||0),0),running:attempts.filter(a=>openOutcome(a.outcome))};
}
const statTiles=list=>`<div class="stats four">${list.map(([v,l,ic,cls="plain"])=>`<div class="stat ${cls}"><span class="stat-icon">${icon(ic,19)}</span><div><strong>${v}</strong><span>${esc(l)}</span></div></div>`).join("")}</div>`;

// ---------------------------------------------------------------- Todo
// Each attempt's <details> remembers the reader's choice across re-renders;
// by default only the latest attempt is open.
const attemptToggled=new Set();
document.addEventListener("toggle",e=>{
  const d=e.target;
  if(!d.dataset?.attempt)return;
  const def=d.dataset.default==="1";
  if(d.open!==def)attemptToggled.add(d.dataset.attempt);else attemptToggled.delete(d.dataset.attempt);
},true);
function outputBlock(id,label,text,truncated){
  if(!text)return "";
  return `<div class="out-block"><div class="out-head"><span class="field-label">${esc(label)}</span>${truncated?`<span class="trunc-tag">truncated</span>`:""}${copyButton(id)}</div><pre id="${id}" class="out-pre" data-keep-scroll tabindex="0">${esc(text)}</pre></div>`;
}
const asText=v=>v===undefined||v===null||v===""?"":typeof v==="string"?v:JSON.stringify(v,null,2);
const attemptTokens=a=>a.usage?(a.usage.tokens??0).toLocaleString("en-US"):"n/a";
function attemptOutput(a){
  const o=a.output||{},id="out-"+domId(attemptKey(a)),calls=o.tool_calls||[];
  const tools=calls.length?`<div class="out-block"><div class="out-head"><span class="field-label">Tool calls <b>${calls.length}</b></span></div><ol class="tool-calls">${calls.map((c,i)=>`<li><div class="tool-head"><code>${esc(c.name)}</code>${c.duration_ms!==undefined?`<span class="muted">${esc(fmtSeconds(c.duration_ms/1000))}</span>`:""}${c.error?`<span class="chip failed">${icon("drop",12)}error</span>`:""}</div>${outputBlock(`${id}-t${i}-in`,"Input",asText(c.input))}${outputBlock(`${id}-t${i}-out`,"Output",asText(c.output))}${c.error?outputBlock(`${id}-t${i}-err`,"Error",asText(c.error)):""}</li>`).join("")}</ol></div>`:"";
  const body=outputBlock(id+"-text","Result",o.text,o.truncated)+tools+outputBlock(id+"-stdout","stdout",o.stdout,o.truncated)+outputBlock(id+"-stderr","stderr",o.stderr,o.truncated)+(a.error?outputBlock(id+"-error","Error",a.error):"");
  const meta=`<div class="att-meta"><span>Run key ${a.run_key?runPageLink(a,a.run_key):"n/a"}</span><span>Tokens ${attemptTokens(a)}</span><span>Revisions ${a.start_rev??"?"} to ${a.end_rev??"..."}</span>${a.ended_at?`<span>Ended <time title="${esc(a.ended_at)}">${esc(stamp(a.ended_at))}</time></span>`:""}${a.retried?`<span>Retried${a.next_attempt_at?" at "+esc(stamp(a.next_attempt_at)):""}</span>`:""}</div>`;
  return meta+(o.truncated?`<p class="notice">${icon("question",15)} The output was truncated: only its start is kept.</p>`:"")+(body||empty(a.outcome==="waiting"?"Waiting for input.":a.outcome==="running"?"Still running: the output appears when the attempt ends.":"No output captured."));
}
function attemptsList(attempts){
  if(!attempts.length)return empty("No attempt yet: the todo has not started.");
  const last=attempts[attempts.length-1];
  const items=attempts.slice().reverse().map(a=>{
    const key=attemptKey(a),def=a===last,open=def!==attemptToggled.has(key);
    return `<details class="attempt kb-row ${esc(a.outcome)}" data-attempt="${esc(key)}" data-default="${def?1:0}"${open?" open":""}><summary class="att-row"><span class="att-n">${runPageLink(a,"#"+a.n)}</span><span><time title="${esc(a.started_at)}">${esc(stamp(a.started_at))}</time></span><span>${a.ended_at?`<time title="${esc(a.ended_at)}">${esc(stamp(a.ended_at))}</time>`:`<span class="muted">running</span>`}</span><span>${liveDuration(a)}</span><span>${workerLinkTo(a.worker)||"n/a"}</span><span>${sessionLinkTo(a.session)||"n/a"}</span><span>${outcomeChip(a.outcome)}</span><span class="att-err">${esc(errorText(a))}</span></summary><div class="att-body">${runPageLink(a,"Open run")} ${versionLine(a)}${attemptOutput(a)}</div></details>`;
  }).join("");
  return `<div class="table-wrap"><div class="attempts"><div class="att-row att-head" aria-hidden="true"><span>#</span><span>Start</span><span>End</span><span>Duration</span><span>Worker</span><span>Session</span><span>Outcome</span><span>Exit or error</span></div>${items}</div></div>`;
}
function retrySchedule(P){
  const n=Math.max(0,(P.max_attempts||1)-1),base=P.backoff_seconds||0,f=P.backoff_factor||1;
  if(!n)return "no retry";
  if(!base)return `${n} immediate ${n===1?"retry":"retries"}`;
  const list=Array.from({length:Math.min(n,8)},(_,i)=>fmtSeconds(base*f**i));
  return list.join(", ")+(n>8?", ...":"");
}
function todoView(parts){
  const r=execRoute(parts),D=insight.data.todo,m=model.missions.get(r.mission),frame=m?.frames.get(r.action);
  const ctx=`<div class="mission-context">${routeLink(["mission",r.mission],icon("mission",14)+esc(m?.title||r.mission),"cause-link")}<span class="slash">/</span><code>${esc(r.action)}</code><span class="ctx-links">${routeLink(["graph",r.mission],icon("graph",14)+"Graph","text-link")}${routeLink(["mem",r.mission,"all",r.action],icon("mem",14)+"Mem frame","text-link")}${routeLink(["attempts",r.mission],icon("list",14)+"Mission attempts","text-link")}<a class="text-link" href="${esc(hash("history",r.mission))}" data-hist-todo="${esc(r.action)}">${icon("history",14)}History</a>${routeLink(["log","q",r.action],icon("log",14)+"Log lines","text-link")}</span></div>`;
  const head=ctx+hero(frame?.title&&frame.title!==r.action?frame.title:r.action,`Execution detail of todo ${r.action} in mission ${r.mission}.`)+"<!--error-->";
  if(!r.mission||!r.action)return hero("Todo","")+empty("Open a todo from a mission, the mem, the history or the log.");
  if(!D||D.key!==r.mission+"/"+r.action)return head+loading("the execution detail");
  const a=D.body.action||{},P=D.body.policy||{},attempts=D.body.attempts||[],next=D.body.next_attempt_at||a.next_attempt_at;
  const left=D.body.attempts_left??Math.max(0,(P.max_attempts||0)-attempts.length);
  // Dependents: the todos of this mission that wait on this one.
  const frames=m?[...m.frames.values()]:[];
  const depChip=id=>{const f=m?.frames.get(id);return todoLink(r.mission,id,`${f?stateChip(f.state):""}<code>${esc(id)}</code>`,"dep-link")};
  const deps=(a.depends_on||frame?.depends||[]),dependents=frames.filter(f=>(f.depends||[]).includes(r.action)).map(f=>f.id);
  const field=(label,value)=>`<div><span class="field-label">${label}</span>${value||`<span class="muted">n/a</span>`}</div>`;
  const header=`<section class="panel">${panelHead("todo","Todo",actionChip(a.status))}<div class="field-grid">${field("State",actionChip(a.status))}${field("Kind",a.kind?`<code>${esc(a.kind)}</code>`:"")}${field("Priority",a.priority!==undefined?`<code>${esc(a.priority)}</code>`:"")}${field("Attempt",a.attempt?`<code>${esc(a.attempt)}</code>`:"")}${field("Worker",workerLinkTo(a.worker))}${field("Session",sessionLinkTo(a.session_id))}${field("Run key",a.run_key?runPageLink(a,a.run_key):"")}${field("Revisions",a.start_revision?`${a.start_revision} to ${a.end_revision||"..."}`:"")}${field("Started",a.started_at?`<time title="${esc(a.started_at)}">${esc(stamp(a.started_at))}</time>`:"")}${field("Outcome",a.outcome?outcomeChip(a.outcome):"")}</div>
    <div class="dep"><span class="field-label">Depends on</span>${deps.length?deps.map(depChip).join(""):"<span>None</span>"}</div><div class="dep"><span class="field-label">Dependents</span>${dependents.length?dependents.map(depChip).join(""):"<span>None</span>"}</div>
    ${a.prompt?`<div class="prompt-box"><div class="kicker">${icon("prompt",15)}Prompt</div><p>${esc(a.prompt)}</p></div>`:""}
    ${a.error?`<div class="pad">${outputBlock("todo-error","Error",a.error)}</div>`:""}
    ${a.proof?.text||a.proof?.sha256?`<div class="pad">${outputBlock("todo-proof","Proof",a.proof.text||"")}${a.proof.sha256?`<div class="att-meta"><span>sha256 <code id="todo-sha">${esc(a.proof.sha256)}</code></span>${copyButton("todo-sha")}</div>`:""}</div>`:""}</section>`;
  const used=attempts.length,success=a.status==="succeeded";
  const summary=success?`${count(used,"attempt")} used`:`${used} used · ${left} left`;
  const policy=`<section class="panel">${panelHead("clock","Retry policy",`<span class="muted">${summary}</span>`)}<div class="field-grid">${field("Max attempts",`<strong>${esc(P.max_attempts??"n/a")}</strong>`)}${field("Backoff",P.backoff_seconds!==undefined?`${esc(fmtSeconds(P.backoff_seconds))} × ${esc(P.backoff_factor??1)}`:"")}${field("Retry schedule",esc(retrySchedule(P)))}${field("Timeout",P.timeout_seconds?esc(fmtSeconds(P.timeout_seconds)):"none")}${field("Attempts used",`<strong>${used}</strong>`)}${success?"":field("Attempts left",`<strong>${esc(left)}</strong>`)}${success?"":field("Next retry",next?`${countdown(next)} <span class="muted">at ${esc(stamp(next))}</span>`:"")}</div>${P.max_attempts?`<div class="pad"><div class="usage" role="img" aria-label="${used} of ${P.max_attempts} attempts used">${Array.from({length:Math.min(P.max_attempts,40)},(_,i)=>`<i class="${attempts[i]?esc(attempts[i].outcome):""}"></i>`).join("")}</div></div>`:""}</section>`;
  const timeline=attempts.length?`<section class="panel">${panelHead("pulse","Attempt timeline")}<div class="chart-wrap">${attemptBar(attempts,next)}</div></section>`:"";
  return head+header+`<div class="two">${policy}${timeline}</div><section class="panel">${panelHead("list","Attempts",`<span class="count-pill">${attempts.length}</span>`)}${attemptsList(attempts)}</section>`;
}

// ---------------------------------------------------------------- Worker
function groupBy(list,key){const g=new Map();for(const x of list){const k=key(x);if(!k)continue;if(!g.has(k))g.set(k,[]);g.get(k).push(x)}return g}
function entityTable(groups,kind){
  if(!groups.size)return empty(`No ${kind} has run an attempt yet.`);
  const link=kind==="worker"?workerLinkTo:sessionLinkTo;
  return `<div class="table-wrap"><table><thead><tr><th>${kind==="worker"?"Worker":"Session"}</th><th>Attempts</th><th>Success rate</th><th>Busy time</th><th>Current todo</th><th>Last seen</th></tr></thead><tbody>${[...groups.entries()].sort((a,b)=>attemptEnd(b[1][b[1].length-1])-attemptEnd(a[1][a[1].length-1])).map(([k,list])=>{const s=attemptStats(list),last=list[list.length-1];
    return `<tr class="kb-row"><td>${link(k)}</td><td>${s.count}</td><td>${s.rate}</td><td>${esc(fmtSeconds(s.busy))}</td><td>${s.running.map(a=>todoLink(a.mission,a.action,`<code>${esc(a.mission)}/${esc(a.action)}</code>`)).join(", ")||'<span class="muted">idle</span>'}</td><td>${esc(agoText(last.ended_at||last.started_at))}</td></tr>`}).join("")}</tbody></table></div>`;
}
function workerView(parts){
  const w=parts[1]||"",D=insight.data.worker;
  if(!w){
    const head=hero("Workers","Every worker that ran an attempt, with its success rate and busy time.")+"<!--error-->";
    if(!D||D.key)return head+loading("the attempts");
    return head+`<section class="panel">${panelHead("worker","Workers")}${entityTable(groupBy(D.body.attempts||[],a=>a.worker),"worker")}</section>`;
  }
  const head=`<div class="mission-context">${routeLink(["worker"],icon("worker",14)+"All workers","cause-link")}</div>`+hero("Worker "+w,"The attempts this worker ran, over time.")+"<!--error-->";
  if(!D||D.key!==w)return head+loading("the attempts");
  const list=(D.body.attempts||[]).filter(a=>a.worker===w),s=attemptStats(list);
  const current=s.running.map(a=>todoLink(a.mission,a.action,`<code>${esc(a.action)}</code>`)).join(", ")||"idle";
  return head+statTiles([[s.count,"Attempts","list"],[s.rate,"Success rate","check","mint"],[esc(fmtSeconds(s.busy)),"Busy time","clock"],[current,"Current todo","todo","amber"]])+
    `<section class="panel">${panelHead("pulse","Attempts over time",`<span class="muted">one lane per mission</span>`)}<div class="chart-wrap">${attemptLanes(list,a=>a.mission,"Attempts of worker "+w)}</div></section><section class="panel">${panelHead("list","Attempts",`<span class="count-pill">${list.length}</span>`)}${attemptTable(list,{worker:false})}</section>`;
}

// ---------------------------------------------------------------- Session
function sessionView(parts){
  const id=parts[1]||"",D=insight.data.session;
  if(!id){
    const head=hero("Sessions","Every session that ran an attempt.")+"<!--error-->";
    if(!D||D.key)return head+loading("the attempts");
    return head+`<section class="panel">${panelHead("session","Sessions")}${entityTable(groupBy(D.body.attempts||[],a=>a.session),"session")}</section>`;
  }
  const head=`<div class="mission-context">${routeLink(["session"],icon("session",14)+"All sessions","cause-link")}<code class="wrap-id">${esc(id)}</code>${copyLinkButton(location.href)}</div>`+hero("Session "+id.slice(0,16),"Its attempts, its mem stack and its log lines.")+"<!--error-->";
  if(!D||D.key!==id)return head+loading("the session");
  const list=(D.body.attempts||[]).filter(a=>a.session===id),s=attemptStats(list),last=list[list.length-1];
  const missions=[...new Set(list.map(a=>a.mission))];
  const memMission=missions[missions.length-1]||(insight.data.mem||[]).find(v=>v.sessions.some(x=>x.id===id))?.mission;
  const links=`<div class="mission-context">${memMission?routeLink(["mem",memMission,id],icon("mem",14)+"Mem stack","secondary small"):""}${routeLink(["log","session",id],icon("log",14)+"All its log lines","secondary small")}<a class="secondary small" href="${esc(hash("history",memMission||"all"))}" data-hist-session="${esc(id)}">${icon("history",14)}Its history</a>${missions.map(m=>routeLink(["mission",m],icon("mission",14)+esc(m),"text-link")).join("")}</div>`;
  const current=s.running.map(a=>todoLink(a.mission,a.action,`<code>${esc(a.action)}</code>`)).join(", ")||(last?"ended":"n/a");
  const logs=(D.logs||[]).slice(-200).map(e=>logLine(e,false)).join("");
  return head+links+statTiles([[s.count,"Attempts","list"],[s.rate,"Success rate","check","mint"],[esc(fmtSeconds(s.busy)),"Busy time","clock"],[current,"Current todo","todo","amber"]])+
    `<section class="panel">${panelHead("pulse","Attempts over time",`<span class="muted">one lane per todo</span>`)}<div class="chart-wrap">${attemptLanes(list,a=>a.action,"Attempts of session "+id)}</div></section><section class="panel">${panelHead("list","Attempts",`<span class="count-pill">${list.length}</span>`)}${attemptTable(list,{session:false})}</section><section class="panel">${panelHead("log","Log lines",`<span class="count-pill">${(D.logs||[]).length}</span>`)}<div class="log-box" id="session-log" data-keep-scroll>${logs||empty("No log line names this session.")}</div></section>`;
}

// ---------------------------------------------------------------- Attempts of a mission
function attemptsView(parts){
  const mission=parts[1]||"",D=insight.aux.attempts,m=model.missions.get(mission);
  const head=(mission?`<div class="mission-context">${routeLink(["mission",mission],icon("mission",14)+esc(m?.title||mission),"cause-link")}${routeLink(["graph",mission],icon("graph",14)+"Graph","text-link")}${routeLink(["mem",mission],icon("mem",14)+"Mem","text-link")}</div>`:"")+hero(mission?"Attempts of "+mission:"All attempts","Every attempt, its worker, session, duration and outcome.")+"<!--error-->";
  if(!D||D.key!==mission)return head+loading("the attempts");
  const list=(D.body.attempts||[]).filter(a=>!mission||a.mission===mission),s=attemptStats(list);
  return head+statTiles([[s.count,"Attempts","list"],[s.rate,"Success rate","check","mint"],[esc(fmtSeconds(s.busy)),"Busy time","clock"],[s.running.length,"Running now","active","amber"]])+
    `<section class="panel">${panelHead("pulse","Attempts over time",`<span class="muted">one lane per ${mission?"todo":"mission"}</span>`)}<div class="chart-wrap">${attemptLanes(list,mission?a=>a.action:a=>a.mission,"Attempts")}</div></section><section class="panel">${panelHead("list","Attempts",`<span class="count-pill">${list.length}</span>`)}${attemptTable(list)}</section>`;
}

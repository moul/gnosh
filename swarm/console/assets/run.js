// A run key remains stable across daemon restarts, graph changes and retries.
const runPageID=a=>a.run_key||"rev-"+a.start_rev;
const runPageHref=a=>hash("run",runPageID(a));
const runPageLink=(a,label)=>routeLink(["run",runPageID(a)],esc(label),"text-link");
insightSections.push("run");
sectionTitle.run="Run";
sectionViews.run=runPage;

sectionLoaders.run=async parts=>{
  if(model.source!=="daemon"||!parts[1])return;
  const detail=await getJSON("/console/v1/runs/"+encodeURIComponent(parts[1]));
  if(!PROJECT&&detail.project){
    location.replace("/p/"+encodeURIComponent(detail.project)+"/"+location.hash);
    return;
  }
  const base="/console/v1/p/"+encodeURIComponent(detail.project);
  const [status]=await Promise.all([
    getJSON(base+"/autopilot/status",{global:true}).catch(()=>null),
    PROJECT&&readProjectGraph()
  ]);
  insight.data.run={key:parts[1],detail,status,base};
};

// The exported journal carries prompts, updates and reports for its fixture.
function journalRun(id){
  const nodes=[...workIndex().nodes.values()].filter(n=>n.type==="Attempt").sort((a,b)=>Date.parse(a.a.started_at)-Date.parse(b.a.started_at));
  const n=nodes.find(n=>n.id===id);
  if(!n)return null;
  const around=list=>{
    const i=list.indexOf(n);
    return {prev:list[i-1]?.id,next:list[i+1]?.id};
  };
  const trace={source:"journal",events:[],history:[]};
  for(const entry of n.m.events.filter(e=>e.run===id||e.id===id)){
    if(!entry.run_events){
      if(entry.kind==="run.log")trace.events.push({kind:"update",at:entry.at,text:entry.text});
      continue;
    }
    trace.source="simulator";
    for(const block of entry.run_events){
      const event={...block,at:entry.at};
      if(event.kind==="memory"){
        if(trace.memory)trace.history.push({after:trace.memory_after,snapshot:trace.memory});
        trace.memory=event;trace.memory_after=trace.events.length;
      }else if(event.kind==="report")trace.final=event;
      else trace.events.push(event);
    }
  }
  return {key:id,detail:{attempt:{...n.a,mission:n.m.id,n:n.a.n||1},prompt:n.m.runs.get(id)?.prompt,
    trace,timeline:around(nodes),mission:around(nodes.filter(x=>x.m===n.m)),
    todo:around(nodes.filter(x=>x.m===n.m&&x.f===n.f))}};
}

function runNeighbors(d,tab){
  const row=(group,title)=>{
    const pair=d[group]||{};
    const link=(key,label)=>pair[key]?routeLink(["run",pair[key],tab],label,"text-link",`data-run-nav="${group}-${key}"`):`<span aria-disabled="true" class="muted">${label}</span>`;
    return `<div><span>${title}</span>${link("prev","← Previous")}${link("next","Next →")}</div>`;
  };
  return `<nav class="run-neighbors" aria-label="Adjacent runs">${row("todo","Todo")}${row("mission","Mission")}${row("timeline","Timeline · k / j")}</nav>`;
}

function runField(title,value,key,diff=false){
  if(!value)return "";
  let body=value;
  if(!diff&&typeof value==="string"&&/^[{[]/.test(value)){
    try{body=JSON.stringify(JSON.parse(value),null,2)}catch{}
  }
  const lines=body.split("\n");
  const content=diff?lines.map(line=>{
    const cls=line.startsWith("+")?"add":line.startsWith("-")?"del":line.startsWith("@@")?"hunk":"";
    return `<span class="${cls}">${esc(line)}</span>`;
  }).join("\n"):esc(body);
  const pre=`<pre class="run-pre${diff?" run-diff":""}">${content}</pre>`;
  if(lines.length>9||body.length>900)return `<details data-queue="run-${esc(key)}"><summary>${esc(title||"Message")} · ${count(lines.length,"line")}</summary>${pre}</details>`;
  return (title?`<small class="field-label">${esc(title)}</small>`:"")+pre;
}

const runEventLabel={event:"Session event",system:"System prompt",prompt:"Task prompt",user:"User",assistant:"Assistant",thinking:"Assistant reasoning",call:"Tool call",result:"Tool result",shell_end:"Background command finished",proposal:"Planner proposal",report:"Final report",turn_result:"Turn complete",update:"Run update"};
const shellTool=name=>["bash","shell","shell_command","exec_command","monitor","taskoutput","taskstop"].includes((name||"").toLowerCase());

const callKey=e=>JSON.stringify([e.agent||"",e.id]);
function runEvent(e,i,calls,seenTurns){
  const call=e.kind==="result"?calls.get(callKey(e)):null;
  const label=runEventLabel[e.kind]||e.kind;
  const tool=e.name||call?.name;
  const shell=shellTool(tool)&&(e.kind==="result"||e.kind==="shell_end");
  const turn=e.turn&&JSON.stringify([e.agent||"",e.turn]);
  const tokens=(!turn||!seenTurns.has(turn))&&e.tokens;
  if(turn&&tokens)seenTurns.add(turn);
  const usage=tokens?`<span>${tokens.input_tokens} in · ${tokens.output_tokens} out${tokens.cache_read_input_tokens?" · "+tokens.cache_read_input_tokens+" cache read":""}${tokens.cache_creation_input_tokens?" · "+tokens.cache_creation_input_tokens+" cache write":""}</span>`:"";
  const title=tool;
  return `<li class="run-event${e.error?" failed":""}"><header><strong>${esc(label)}</strong>${title?`<code>${esc(title)}</code>`:""}${e.at?`<time title="${esc(e.at)}" datetime="${esc(e.at)}">${esc(stamp(e.at))} UTC</time>`:""}</header>
    ${e.agent?`<small>Agent ${esc(e.agent)}</small>`:""}
    ${runField(e.kind==="prompt"?"Attachments":"Arguments",e.args,i+"-args")}
    ${runField(shell&&!e.split&&!e.stdout&&!e.stderr?"stdout + stderr":"",shell&&(e.text===e.stdout||e.text===e.stderr)?"":e.text,i+"-text")}
    ${runField("stdout",e.stdout||(e.split?"(empty)":""),i+"-out")}${runField("stderr",e.stderr||(e.split?"(empty)":""),i+"-err")}
    ${runField("Diff",e.diff,i+"-diff",true)}
    ${e.meta?`<details data-queue="run-meta-${i}"><summary>${e.kind==="prompt"?"Prompt context":["report","turn_result"].includes(e.kind)?"Session receipt":e.kind==="event"?"Event details":"Result metadata"}</summary>${runField("",e.meta,i+"-meta")}</details>`:""}
    ${runField("Driver receipt",e.receipt,i+"-receipt")}
    <footer>${e.id?`<code>${esc(e.id)}</code>`:""}${usage}${e.exit_code!=null?`<span>Exit ${esc(e.exit_code)}</span>`:""}${e.error?"<span>Failed</span>":""}</footer></li>`;
}

function runConversation(d,shellOnly){
  const {attempt:a,trace}=d,events=[...(trace?.events||[])];
  if(d.prompt&&!events.some(e=>e.kind==="prompt"))events.splice(events[0]?.kind==="system"?1:0,0,{kind:"prompt",text:d.prompt,at:a.started_at});
  if(!trace||trace.source==="receipt"){
    for(const [i,c] of (a.output?.tool_calls||[]).entries()){
      events.push({kind:"call",id:"receipt-"+i,name:c.name,args:c.input},{kind:"result",id:"receipt-"+i,text:c.output||c.error,error:!!c.error});
    }
  }
  const receipt=a.output?.text||a.output?.stderr||a.error;
  if(trace?.final)events.push({...trace.final,at:trace.final.at||a.ended_at,receipt:receipt&&receipt!==trace.final.text?receipt:"",exit_code:a.exit_code,error:trace.final.error||a.outcome==="failed"});
  else if(a.ended_at&&receipt)events.push({kind:"report",at:a.ended_at,text:receipt,exit_code:a.exit_code});
  const calls=new Map(events.filter(e=>e.kind==="call").map(e=>[callKey(e),e]));
  const seenTurns=new Set();
  const visible=events.map((e,i)=>({e,i})).filter(({e})=>!shellOnly||e.kind==="shell_end"||(e.kind==="call"&&shellTool(e.name))||(e.kind==="result"&&shellTool(calls.get(callKey(e))?.name)));
  const partial=!trace||["journal","receipt"].includes(trace.source);
  const note=trace?.source==="planner"?"Planner request and proposal. The planner protocol exposes no shell or session memory.":trace?.truncated?"Capture limit reached. Some content was shortened or omitted.":partial?"Only the recorded journal and receipt are available for this run.":"";
  const missing=shellOnly?(partial||trace?.truncated||trace?.source==="planner"?"No shell commands in the available capture.":a.ended_at?"No shell commands ran.":"No shell commands yet."):"Waiting for session events.";
  return `<section class="work-card">${workHeading(shellOnly?"log":"prompt",shellOnly?"Shell":"Conversation")}${note?`<p class="notice">${esc(note)}</p>`:""}${visible.length?`<ol class="run-stream">${visible.map(({e,i})=>runEvent(e,i,calls,seenTurns)).join("")}</ol>`:empty(missing)}</section>`;
}

function runMemoryView(d,chosen){
  const past=d.trace?.history||[];
  const point=chosen&&past.find(p=>String(p.after)===chosen);
  const snap=point?point.snapshot:d.trace?.memory;
  const picker=past.length?`<label class="run-mem-picker">Snapshot <select id="run-memory-point"><option value="">Latest</option>${past.map(p=>`<option value="${p.after}" ${p===point?"selected":""}>After event ${p.after} · ${esc(stamp(p.snapshot.at))}</option>`).join("")}</select></label>`:"";
  const a=d.attempt,connected=model.source==="daemon";
  const links=routeLink(connected?["mem",a.mission]:["mission",a.mission,"mem",a.action],"Mission memory","text-link")+(connected&&a.session?routeLink(["mem",a.mission,a.session,a.action,String(a.end_rev||0)],"Session stack","text-link"):"");
  let mem;
  try{mem=JSON.parse(snap?.text)}catch{}
  const frames=(title,list)=>`<div class="run-memory-part"><h3>${title}</h3>${list?.length?`<ol>${list.map(f=>`<li><strong>${esc(f.frame||f.ID||"")}</strong> ${esc(f.op||"")} ${esc([f.label||f.Label,f.result].filter(Boolean).join(" · "))}${(f.thoughts||[]).map(n=>`<p>${esc(n.name)} · ${esc(n.text)}</p>`).join("")}</li>`).join("")}</ol>`:empty(title==="Stack"?"The stack is empty.":"No frame changes recorded.")}</div>`;
  const memoryState=mem?.state||mem||{};
  const notes=["facts","rules","thoughts"].map(k=>{
    const list=memoryState[k];
    if(!Array.isArray(list)||!list.length)return "";
    return `<h3>${esc(k[0].toUpperCase()+k.slice(1))}</h3><dl class="notes">${list.map(n=>`<dt>${esc(n.name)}</dt><dd>${esc(n.text)}</dd>`).join("")}</dl>`;
  }).join("");
  const content=mem?frames("Stack",mem.stack)+frames("Frame history",mem.frames||mem.popped)+notes+(mem.state?`<details data-queue="memory-state"><summary>Full memory state</summary>${runField("",asText(mem.state),"state")}</details>`:"")+(mem.error?`<p>${esc(mem.error)}</p>`:""):snap?runField("Captured memory",snap.text,"state"):empty("No memory snapshot recorded for this run.");
  return `<section class="work-card run-memory">${workHeading("mem","Memory")}<div class="run-mem-links">${links}${picker}</div>${snap?.at?`<p class="muted">Snapshot · ${esc(stamp(snap.at))} UTC</p>`:""}${content}</section>`;
}

function runActions(data){
  const {detail:d,status,base}=data;
  if(!status?.control_enabled||status.role==="viewer")return "";
  const intent=["paused","draining"].includes(status.state)?"resume":"pause";
  const disabled=!online||postingControl||["paused","draining"].includes(status.controls?.global?.mode);
  const command=(name,label)=>`<button class="secondary small" data-intent="${name}" data-path="${esc(base+"/autopilot/control")}" ${disabled||name==="step"&&status.state==="step"?"disabled":""}>${label}</button>`;
  let buttons=command(intent,intent==="pause"?"Pause project":"Resume project");
  if(status.role==="admin"){
    buttons+=command("step","Step project");
    for(const h of d.waiting||[]){
      const node=[h.mission,...h.id.split("/")].map(encodeURIComponent).join("/");
      for(const [act,label] of h.kind==="gate"?[["approve","Approve"],["reject","Reject"]]:[["done","Mark human done"]]){
        buttons+=`<button class="secondary small" data-decision="${act}" data-path="${esc(base+"/"+h.kind+"/"+act+"/"+node)}">${label} · ${esc(h.id)}</button>`;
      }
    }
    if(d.retry)buttons+=`<button class="secondary small" data-retry-run data-path="${esc(base+"/runs/"+encodeURIComponent(data.key)+"/retry")}">Retry todo</button>`;
  }
  return `<div class="run-actions" aria-label="Run actions">${buttons}<span role="status">${esc(controlMessage)}</span></div>`;
}

function runPage(parts){
  const key=parts[1],tab=parts[2]||"conversation";
  const data=model.source==="daemon"?insight.data.run:journalRun(key);
  if(!data||data.key!==key)return hero("Run","")+"<!--error-->"+(insight.error.run||model.source!=="daemon"?empty("Run unavailable."):loading("the run"));
  const d=data.detail,a=d.attempt,w=workIndex(),mission=missionHref(a.mission);
  const parents=(w.incoming.get(mission)||[]).filter(e=>e.kind==="contains").map(e=>w.nodes.get(e.from)).filter(n=>n?.type==="Goal");
  const goalLinks=parents.map(n=>`<a href="${esc(n.href)}">${esc(n.title)}</a>`).join(" / ");
  const crumbs=[routeLink(["overview"],esc(d.project||PROJECT||"Project")),goalLinks||"No goal",routeLink(["mission",a.mission],esc(a.mission)),todoLink(a.mission,a.action,esc(a.action)),`Run ${esc(a.n)}`];
  const tabs=["conversation","memory","shell"].map(t=>routeLink(["run",key,t==="conversation"?"":t],t[0].toUpperCase()+t.slice(1),t===tab?"current":"",t===tab?'aria-current="page"':"")).join("");
  return `<div class="run-page"><nav class="run-crumbs" aria-label="Breadcrumb">${crumbs.join("<span>›</span>")}</nav><div class="page-title"><div><h1>Run ${esc(a.n)}</h1><p>${esc(a.action)} · <code>${esc(key)}</code></p></div>${outcomeChip(a.outcome)}</div>
    <div class="att-meta"><span>${esc(stamp(a.started_at))} UTC</span><span>${liveDuration(a)}</span>${a.session?sessionLinkTo(a.session):""}<span>${d.trace?.source==="simulator"?"Simulated session":esc(a.model||"")}</span></div>
    <!--error-->${runActions(data)}${runNeighbors(d,parts[2])}<nav class="tabs" aria-label="Run sections">${tabs}</nav>${tab==="memory"?runMemoryView(d,parts[3]):runConversation(d,tab==="shell")}</div>`;
}

document.addEventListener("change",e=>{
  if(e.target.id!=="run-memory-point")return;
  const href=hash("run",readRoute()[1],"memory",e.target.value);
  if(history.state?.runOrigin){history.replaceState(history.state,"",href);routeChanged()}
  else location.hash=href;
});

// Metrics and the diagnostic reads shared with the home, graph and timeline.
sectionViews.metrics=p=>metricsView(p);

// ---------------------------------------------------------------- Shared data
// mxJournal is a client-side tail of /console/v1/history, read incrementally
// with after=<head>, so the burndown and the overview ticker share one copy.
const mxJournal={head:0,entries:[],error:""};
const mxAt=s=>s?Date.parse(s):NaN;
// Bound each response even when the daemon has accumulated many hours of
// output. Concurrent route changes share the same in-flight journal read.
let journalRead;
function mxLoadJournal(){
  if(!journalRead)journalRead=readJournalPage().finally(()=>journalRead=null);
  return journalRead;
}
const journalPage=(after,limit)=>getJSON("/console/v1/history?"+new URLSearchParams({after:String(after),limit:String(limit)}));
async function readJournalPage(){
  try{
    let b=await journalPage(mxJournal.head,128);
    if(b.head<mxJournal.head||b.head-mxJournal.head>128){
      b=await journalPage(Math.max(0,b.head-128),128);
      mxJournal.entries=[];mxJournal.head=0;
    }
    const fresh=(b.entries||[]).filter(e=>e.rev>mxJournal.head);
    if(fresh.length){mxJournal.entries=mxJournal.entries.concat(fresh).slice(-20000);mxJournal.head=fresh.at(-1).rev}
    mxJournal.error="";
  }catch(e){mxJournal.error=String(e.message||e)}
}
// Metrics replay needs the earlier transitions too. The home and timeline
// can already display the head while the chart reader catches up.
async function metricsJournal(){
  await mxLoadJournal();
  const first=mxJournal.entries[0]?.rev,after=Math.max(0,mxJournal.head-20000);
  if(!first||first<=after+1)return;
  const prior=[];
  for(let rev=after;rev<first-1;){
    const b=await journalPage(rev,Math.min(128,first-1-rev));
    if(!b.entries?.length)return;
    prior.push(...b.entries);rev=prior.at(-1).rev;
  }
  if(mxJournal.entries[0]?.rev===first)mxJournal.entries=prior.concat(mxJournal.entries).slice(-20000);
}
// mxLoadAttempts stores /console/v1/attempts into insight.data.attempts; a
// failure is kept in insight.data.attemptsError so the other charts still draw.
async function mxLoadAttempts(){
  try{insight.data.attempts=await getJSON("/console/v1/attempts?limit=2000");insight.data.attemptsError="";}
  catch(e){insight.data.attemptsError=String(e.message||e)}
}
// mxSig changes whenever the attempts or the journal tail change, so
// refreshInsight sees a difference and renders (live durations included).
function mxSig(){
  const a=insight.data.attempts,list=a?.attempts||[];
  return [a?.head,list.length,list.some(x=>openOutcome(x.outcome))?a.now:"",mxJournal.head,insight.data.attemptsError,mxJournal.error].join("|");
}
sectionLoaders.metrics=async()=>{
  const [m]=await Promise.all([getJSON("/console/v1/metrics"),mxLoadAttempts(),metricsJournal()]);
  insight.data.metrics={...m,_sig:mxSig()};
};
document.addEventListener("click",event=>{
  const range=event.target.closest("[data-range]");
  if(range){metricsRange.span=range.dataset.range;render();}
});

// ---------------------------------------------------------------- Metrics
// metricsRange filters every chart of the Metrics page.
const metricsRange={span:"all"};
const mxSpans=[["5m","5 m",300e3],["15m","15 m",900e3],["1h","1 h",3600e3],["all","All",Infinity]];
// mxWindow cuts the samples and attempts to the selected range. The state at
// the start of the range is carried in, and the last sample out to now.
function mxWindow(m){
  const now=mxAt(m.now)||Date.now(),span=(mxSpans.find(s=>s[0]===metricsRange.span)||mxSpans[3])[2];
  const atts=insight.data.attempts?.attempts||[],S=m.samples||[];
  let t0=now-span;
  if(span===Infinity){
    t0=now-60e3;
    for(const s of S){const t=mxAt(s.at);if(t<t0)t0=t;}
    for(const a of atts){const t=mxAt(a.started_at);if(t<t0)t0=t;}
  }
  const before=S.filter(s=>mxAt(s.at)<t0).pop(),inside=S.filter(s=>mxAt(s.at)>=t0);
  const samples=[...(before?[{...before,at:new Date(t0).toISOString()}]:[]),...inside];
  if(samples.length&&mxAt(samples[samples.length-1].at)<now)samples.push({...samples[samples.length-1],at:new Date(now).toISOString()});
  const attempts=atts.filter(a=>(a.ended_at?mxAt(a.ended_at):now)>=t0);
  return {now,t0,samples,attempts};
}
const mxWorkers=A=>[...new Set(A.map(a=>a.worker||"none"))].sort((a,b)=>a.localeCompare(b,undefined,{numeric:true}));
function mxTip(a,now){
  const s=mxAt(a.started_at),e=a.ended_at?mxAt(a.ended_at):now;
  return `${a.mission} / ${a.action} · attempt ${a.n} on ${a.worker||"no worker"}\n${a.outcome.replace("_"," ")}, ${chartDur(a.duration_seconds)} (${chartClock(s)} to ${a.ended_at?chartClock(e):"now"})${a.retried?"\nretried after this attempt":""}${a.error?"\n"+a.error:""}`;
}
// mxGantt: one lane per worker, one bar per attempt, coloured by outcome.
function mxGantt(A,t0,now){
  if(!A.length)return chartEmpty("No attempt overlaps this time range: no worker ran a todo in it.");
  const lanes=mxWorkers(A),t1=now+(now-t0)*.02,W=960,L=64,R=14,T=6,LH=24,h=lanes.length*LH,H=T+h+34,w=W-L-R;
  const x=t=>L+(Math.min(t1,Math.max(t0,t))-t0)/(t1-t0)*w;
  let s="";
  lanes.forEach((ln,i)=>{
    const y=T+i*LH;
    s+=`<rect class="lane${i%2?" odd":""}" x="${L}" y="${y}" width="${w}" height="${LH}"/>`+(ln==="none"?`<text x="${L-8}" y="${y+16}" text-anchor="end">none</text>`:`<a href="${esc(hash("worker",ln))}"><title>Open worker ${esc(ln)}</title><text class="lane-label" x="${L-8}" y="${y+16}" text-anchor="end">${esc(ln)}</text></a>`);
  });
  for(const a of A){
    const s0=mxAt(a.started_at),e=a.ended_at?mxAt(a.ended_at):now;
    if(!Number.isFinite(s0))continue;
    const x1=x(s0),x2=Math.max(x1+2,x(e)),y=T+lanes.indexOf(a.worker||"none")*LH+4;
    s+=`<a href="${esc(runPageHref(a))}"><rect class="bar ${esc(a.outcome)}" x="${x1.toFixed(1)}" y="${y}" width="${(x2-x1).toFixed(1)}" height="${LH-8}" rx="2" fill="${outcomeColors[a.outcome]||chartColors.open}"><title>${esc(mxTip(a,now))}</title></rect></a>`;
  }
  const xn=x(now).toFixed(1);
  s+=chartTimeAxis(t0,t1,L,W-R,T+h)+`<line class="now-line" x1="${xn}" x2="${xn}" y1="${T-2}" y2="${T+h}"/><text class="now-label" x="${xn}" y="${T+h+30}" text-anchor="middle">now</text>`;
  return `<figure class="chart mx-gantt"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Attempts per worker over time">${s}</svg>${chartLegend(Object.entries(outcomeColors).map(([k,c])=>[k.replace("_"," "),c,A.filter(a=>a.outcome===k).length]))}</figure>`;
}
// mxHeatmap: busy seconds per worker and UTC hour of day.
function mxHeatmap(A,t0,now){
  const list=A.filter(a=>Number.isFinite(mxAt(a.started_at)));
  if(!list.length)return chartEmpty("No attempt in this range, so no worker has busy time to show.");
  const lanes=mxWorkers(list),cells=lanes.map(()=>Array.from({length:24},()=>({s:0,n:0})));
  for(const a of list){
    const row=cells[lanes.indexOf(a.worker||"none")],st=mxAt(a.started_at),end=Math.min(now,a.ended_at?mxAt(a.ended_at):now);
    if(st>=t0)row[new Date(st).getUTCHours()].n++;
    let c=Math.max(t0,st),guard=0;
    while(c<end&&guard++<800){const nx=Math.min(end,(Math.floor(c/3600e3)+1)*3600e3);row[new Date(c).getUTCHours()].s+=(nx-c)/1000;c=nx;}
  }
  const max=Math.max(1e-9,...cells.flat().map(c=>c.s)),W=640,L=44,R=8,T=4,CH=22,cw=(W-L-R)/24,H=T+lanes.length*CH+20;
  let s="";
  lanes.forEach((ln,i)=>{
    const y=T+i*CH;
    s+=`<text x="${L-6}" y="${y+15}" text-anchor="end">${esc(ln)}</text>`;
    cells[i].forEach((c,hr)=>{s+=`<rect class="cell${c.s?"":" cell0"}" x="${(L+hr*cw+1).toFixed(1)}" y="${y+1}" width="${(cw-2).toFixed(1)}" height="${CH-2}" rx="2"${c.s?` fill="${chartColors.running}" fill-opacity="${(.12+.88*c.s/max).toFixed(2)}"`:""}><title>${esc(`${ln}, ${String(hr).padStart(2,"0")}:00 to ${String(hr+1).padStart(2,"0")}:00 UTC: ${chartDur(c.s)} busy, ${count(c.n,"attempt")} started`)}</title></rect>`;});
  });
  for(let hr=0;hr<24;hr+=3)s+=`<text x="${(L+hr*cw+cw/2).toFixed(1)}" y="${H-4}" text-anchor="middle">${String(hr).padStart(2,"0")}h</text>`;
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Worker activity by hour of day">${s}</svg><figcaption class="legend"><span>Darker = busier; the busiest cell holds <b>${esc(chartDur(max))}</b> of attempt time.</span></figcaption></figure>`;
}
// mxHistogram: durations of finished attempts in 12 bins, p50 and p90 marked.
function mxHistogram(A){
  const d=A.filter(a=>!openOutcome(a.outcome)&&Number.isFinite(a.duration_seconds)).map(a=>a.duration_seconds).sort((x,y)=>x-y);
  if(!d.length)return chartEmpty("No finished attempt in this range, so there is no duration to bin yet.");
  const top=Math.max(d[d.length-1],.001),N=12,bw=top/N,counts=Array(N).fill(0);
  d.forEach(v=>counts[Math.min(N-1,Math.floor(v/bw))]++);
  const W=640,H=200,L=42,R=12,T=20,B=26,w=W-L-R,h=H-T-B,cmax=niceMax(Math.max(...counts));
  let s="";
  for(const f of [0,.5,1]){const yy=T+h-f*h;s+=`<line class="grid" x1="${L}" x2="${W-R}" y1="${yy}" y2="${yy}"/><text x="${L-6}" y="${yy+4}" text-anchor="end">${Math.round(cmax*f)}</text>`;}
  counts.forEach((c,i)=>{if(!c)return;const bh=c/cmax*h;s+=`<rect x="${(L+i*w/N+1).toFixed(1)}" y="${(T+h-bh).toFixed(1)}" width="${(w/N-2).toFixed(1)}" height="${bh.toFixed(1)}" rx="2" fill="${chartColors.succeeded}"><title>${esc(`${chartDur(i*bw)} to ${chartDur((i+1)*bw)}: ${count(c,"attempt")}`)}</title></rect>`;});
  const p50=chartQuantile(d,.5),p90=chartQuantile(d,.9);
  for(const [name,val,side] of [["p50",p50,"end"],["p90",p90,"start"]]){
    const xx=L+val/top*w,anchor=side==="start"&&xx>W-90?"end":side==="end"&&xx<L+70?"start":side;
    s+=`<line class="marker" x1="${xx.toFixed(1)}" x2="${xx.toFixed(1)}" y1="${T-4}" y2="${T+h}"><title>${name}: ${esc(chartDur(val))}</title></line><text class="marker-label" x="${(xx+(anchor==="start"?4:-4)).toFixed(1)}" y="${T-8}" text-anchor="${anchor}">${name} ${esc(chartDur(val))}</text>`;
  }
  s+=`<line class="axis" x1="${L}" x2="${W-R}" y1="${T+h}" y2="${T+h}"/><text x="${L}" y="${H-6}">0 s</text><text x="${L+w/2}" y="${H-6}" text-anchor="middle">${esc(chartDur(top/2))}</text><text x="${W-R}" y="${H-6}" text-anchor="end">${esc(chartDur(top))}</text>`;
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Attempt duration histogram">${s}</svg><figcaption class="legend"><span>${count(d.length,"finished attempt")}</span><span>p50 <b>${esc(chartDur(p50))}</b></span><span>p90 <b>${esc(chartDur(p90))}</b></span><span>max <b>${esc(chartDur(top))}</b></span></figcaption></figure>`;
}
// mxFailures: failed, timed out and retried attempts per time bucket.
function mxFailures(A,t0,now){
  const span=now-t0,size=[60e3,300e3,900e3,3600e3,21600e3].find(b=>span/b<=60)||86400e3;
  const start=Math.floor(t0/size)*size,n=Math.max(1,Math.ceil((now-start)/size));
  const times=Array.from({length:n},(_,i)=>start+i*size),f=Array(n).fill(0),to=Array(n).fill(0),re=Array(n).fill(0);
  for(const a of A){
    if(!a.ended_at)continue;
    const e=mxAt(a.ended_at);if(!(e>=t0))continue;
    const i=Math.min(n-1,Math.max(0,Math.floor((e-start)/size)));
    if(a.outcome==="failed")f[i]++;
    if(a.outcome==="timed_out")to[i]++;
    if(a.retried)re[i]++;
  }
  if(![...f,...to,...re].some(Boolean))return chartEmpty(A.length?`No failure, timeout or retry among the ${count(A.length,"attempt")} in this range.`:"No attempt in this range, so nothing failed or was retried.");
  return timeChart({times,bars:true,series:[{name:"failed",color:outcomeColors.failed,values:f},{name:"timed out",color:outcomeColors.timed_out,values:to},{name:"retried",color:chartColors.retried,values:re}],label:"Failures, timeouts and retries"})+`<p class="muted mx-note">One group of bars per ${size/60e3} min, by the end time of each attempt; legend values are the last bucket.</p>`;
}
// mxBurndown replays the journal per mission: remaining = todos not succeeded.
function mxBurndown(t0,now){
  if(mxJournal.error&&!mxJournal.entries.length)return chartEmpty(`The journal did not answer (${mxJournal.error}), so the burndown cannot be replayed.`);
  const per=new Map();
  for(const e of mxJournal.entries){
    const t=mxAt(e.at);
    if(!e.mission||!Number.isFinite(t))continue;
    let st=per.get(e.mission);
    if(!st)per.set(e.mission,st={status:new Map(),rem:0,points:[]});
    const set=(id,to)=>{const was=st.status.get(id);if(was===to)return;st.rem+=(to!=="succeeded"?1:0)-(was!==undefined&&was!=="succeeded"?1:0);st.status.set(id,to);};
    for(const id of e.actions||[])if(!st.status.has(id))set(id,"pending");
    if(e.action&&!st.status.has(e.action))set(e.action,"pending");
    if(e.kind==="action.status"&&e.action&&e.to)set(e.action,e.to);
    const last=st.points[st.points.length-1];
    if(!last||last[1]!==st.rem)st.points.push([t,st.rem]);
  }
  const order=[...model.missions.keys(),...per.keys()].filter((id,i,a)=>a.indexOf(id)===i&&per.has(id));
  const shown=order.slice(0,chartSeries.length);
  const series=shown.map((id,i)=>{
    const p=per.get(id).points,before=p.filter(q=>q[0]<t0).pop(),pts=[...(before?[[t0,before[1]]]:[]),...p.filter(q=>q[0]>=t0)];
    if(pts.length)pts.push([now,pts[pts.length-1][1]]);
    return {name:id,color:chartSeries[i],points:pts};
  });
  const more=order.length>shown.length?`<p class="muted mx-note">${order.length-shown.length} more missions are not drawn.</p>`:"";
  return chartLines({series,t0,t1:now,step:true,label:"Burndown per mission",empty:"No mission has a todo in the journal for this range, so nothing burns down yet."})+more;
}
function metricsView(){
  const m=insight.data.metrics;
  const head=hero("Metrics","Missions and todos by state, throughput, latency, retries and worker use, from the journal and the attempts.")+"<!--error-->";
  if(!m)return head+loading("the series");
  const {now,t0,samples:S,attempts:A}=mxWindow(m),times=S.map(s=>mxAt(s.at));
  const by=(field,keys)=>keys.map(k=>({name:k,color:chartColors[k],values:S.map(s=>(s[field]||{})[k]||0)}));
  const delta=S.map((s,i)=>i?Math.max(0,s.done-S[i-1].done):0);
  const tiles=[[m.latency.p50.toFixed(1)+" s","Todo latency p50"],[m.latency.p90.toFixed(1)+" s","Todo latency p90"],[m.done_last_minute,"Done in the last minute"],[Math.round(m.utilisation*100)+" %","Worker utilisation"],[m.totals.retries,"Retries"],[m.totals.failed,"Failures"]];
  const range=`<div class="mx-range"><span class="field-label">Time range</span><span class="toggle" role="group" aria-label="Time range">${mxSpans.map(([k,l])=>`<button type="button" data-range="${k}" aria-pressed="${metricsRange.span===k}">${l}</button>`).join("")}</span><span class="muted">${chartClock(t0)} to ${chartClock(now)} UTC · ${count(A.length,"attempt")} · ${count(S.length,"sample")}</span></div>`;
  const attErr=insight.data.attemptsError,noAtt=attErr&&!insight.data.attempts?chartEmpty(`The attempts route did not answer (${attErr}), so this chart has no data.`):"";
  const chart=(title,ic,body,cls="")=>`<section class="panel${cls?" "+cls:""}">${panelHead(ic,title)}<div class="chart-wrap">${body}</div></section>`;
  const noSample="No sample in this range: samples are taken when the journal changes.";
  return head+range+`<div class="stats six">${tiles.map(([v,l])=>`<div class="stat plain"><div><strong>${esc(v)}</strong><span>${esc(l)}</span></div></div>`).join("")}</div><div class="mx-grid">`+
    chart("Workers: attempts over time","sessions",noAtt||mxGantt(A,t0,now),"wide")+
    chart("Cumulative flow: todos by state","tree",chartStackArea({times,series:["succeeded","failed","blocked","waiting","running","starting","pending"].map(k=>({name:k,color:chartColors[k],values:S.map(s=>(s.todos||{})[k]||0)})),label:"Cumulative flow of todos by state",empty:noSample}))+
    chart("Queue depth","list",S.length?timeChart({times,series:[{name:"pending",color:chartColors.pending,values:S.map(s=>(s.todos||{}).pending||0)},{name:"active",color:chartColors.active,values:S.map(s=>s.active||0)}],label:"Queue depth"}):chartEmpty(noSample))+
    chart("Burndown per mission","roadmap",mxBurndown(t0,now))+
    chart("Attempt duration","clock",noAtt||mxHistogram(A))+
    chart("Failures, timeouts and retries","drop",noAtt||mxFailures(A,t0,now))+
    chart("Worker activity by hour of day (UTC)","metrics",noAtt||mxHeatmap(A,t0,now))+
    chart("Todos by state","tree",timeChart({times,series:by("todos",["pending","running","waiting","succeeded","failed","blocked"]),label:"Todos by state"}))+
    chart("Missions by state","mission",timeChart({times,series:by("missions",["pending","running","succeeded","failed"]),label:"Missions by state"}))+
    chart("Throughput: todos done per sample","pulse",timeChart({times,bars:true,series:[{name:"done",color:chartColors.done,values:delta}],label:"Throughput"}))+
    chart("Retries and failures (cumulative)","drop",timeChart({times,series:[{name:"retries",color:chartColors.retries,values:S.map(s=>s.retries)},{name:"failures",color:chartColors.failed,values:S.map(s=>s.failed)}],label:"Retries and failures"}))+
    chart("Worker utilisation","sessions",timeChart({times,max:1,format:v=>Math.round(v*100)+" %",series:[{name:`active of ${m.workers}`,color:chartColors.utilisation,values:S.map(s=>m.workers?Math.min(1,s.active/m.workers):0)}],label:"Worker utilisation"}))+
    `<section class="panel">${panelHead("clock","Todo latency")}<p class="latency">${m.latency.count} finished todos · p50 <b>${m.latency.p50.toFixed(1)} s</b> · p90 <b>${m.latency.p90.toFixed(1)} s</b> · max <b>${m.latency.max.toFixed(1)} s</b></p></section></div>`;
}

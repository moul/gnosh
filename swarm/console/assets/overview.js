// ---------------------------------------------------------------- Overview
// The dashboard at #/overview: KPI tiles with sparklines, a live journal
// ticker, a mini roadmap graph and the attempts running now. It reuses the
// shared loaders of graphs.js (mxLoadAttempts, mxLoadJournal).
insightSections.push("overview");
sectionTitle.overview="Overview";
sectionViews.overview=p=>overviewView(p);
sectionLoaders.overview=async()=>{
  const [m]=await Promise.all([getJSON("/console/v1/metrics"),mxLoadAttempts(),mxLoadJournal()]);
  insight.data.overview={m,sig:mxSig()};
};
navExtra.push(["overview","Overview",["overview"],"metrics"]);

// ovThroughput is todos done per hour over the last hour of samples,
// extrapolated when the samples cover less than an hour.
function ovThroughput(S,now){
  if(!S.length)return {rate:0,partial:true};
  const last=S[S.length-1],cut=now-3600e3,base=S.filter(s=>mxAt(s.at)<=cut).pop();
  if(base)return {rate:last.done-base.done,partial:false};
  const secs=(now-mxAt(S[0].at))/1000;
  return {rate:secs>0?(last.done-S[0].done)*3600/secs:0,partial:true};
}
function ovTile(label,value,sub,spark,href=hash("metrics")){
  return `<a class="ov-tile" href="${esc(href)}"><span class="ov-label">${esc(label)}</span><strong>${esc(value)}</strong><small>${esc(sub)}</small>${spark}</a>`;
}
// ovMini draws the roadmap small and still: each node links to its subgraph.
function ovMini(){
  const {nodes,edges}=gxRoadmap();
  if(!nodes.length)return empty("No mission in the feed yet.");
  const NW=190,NH=62,byId=Object.fromEntries(nodes.map(n=>[n.id,n]));
  const xs=nodes.map(n=>n.x),ys=nodes.map(n=>n.y),x0=Math.min(...xs)-16,y0=Math.min(...ys)-16,w=Math.max(...xs)+NW+16-x0,h=Math.max(...ys)+NH+16-y0;
  const e=edges.filter(e=>byId[e.from]&&byId[e.to]).map(e=>{const a=byId[e.from],b=byId[e.to],x1=a.x+NW,y1=a.y+NH/2,x2=b.x,y2=b.y+NH/2,mx=(x1+x2)/2;return `<path class="edge" d="M${x1} ${y1}C${mx} ${y1} ${mx} ${y2} ${x2} ${y2}"/>`}).join("");
  const n=nodes.map(n=>`<a href="${esc(n.href)}" class="gnode ${esc(n.state)}"><title>${esc(`${n.title}: ${n.state}, ${n.sub}`)}</title><rect x="${n.x}" y="${n.y}" width="${NW}" height="${NH}" rx="8"/><text x="${n.x+12}" y="${n.y+26}" class="t">${esc(String(n.title).slice(0,22))}</text><text x="${n.x+12}" y="${n.y+46}" class="s">${esc(String(n.sub).slice(0,28))}</text></a>`).join("");
  return `<svg class="ov-mini" viewBox="${x0} ${y0} ${w} ${h}" role="img" aria-label="Roadmap graph">${e}${n}</svg>`;
}
function overviewView(){
  const d=insight.data.overview;
  const head=hero("Overview","The swarm at a glance: missions, todos, throughput, latency, failures and workers, with what runs now and the latest journal entries.")+"<!--error-->";
  if(!d)return head+loading("the dashboard");
  const m=d.m,S=m.samples||[],now=mxAt(m.now)||Date.now(),last=S[S.length-1]||m.totals||{};
  const todos=last.todos||{},missions=last.missions||{};
  const atts=insight.data.attempts?.attempts||[],attErr=insight.data.attemptsError;
  // Active missions.
  const missionTotal=Object.values(missions).reduce((a,b)=>a+b,0);
  const activeM=(missions.running||0)+(missions.active||0);
  // Todos by state, as one stacked bar.
  const todoKeys=["succeeded","failed","blocked","running","starting","pending"];
  const todoTotal=todoKeys.reduce((a,k)=>a+(todos[k]||0),0);
  const todoBar=chartStackBar(todoKeys.map(k=>({name:k,value:todos[k]||0,color:chartColors[k]})),"Todos by state");
  // Throughput, latency and failure rate.
  const tp=ovThroughput(S,now);
  const fin=atts.filter(a=>a.outcome!=="running"&&a.ended_at&&Number.isFinite(a.duration_seconds)).sort((a,b)=>mxAt(a.ended_at)-mxAt(b.ended_at));
  const p90s=fin.map((_,i)=>chartQuantile(fin.slice(Math.max(0,i-19),i+1).map(a=>a.duration_seconds).sort((a,b)=>a-b),.9));
  const t=m.totals||last,finished=(t.done||0)+(t.failed||0),rate=finished?(t.failed||0)/finished:0;
  const busy=last.active||0;
  const tiles=[
    ovTile("Active missions",String(activeM),`of ${missionTotal} missions`,chartSpark(S.map(s=>((s.missions||{}).running||0)+((s.missions||{}).active||0)),{title:"Active missions over time"})),
    ovTile("Todos by state",String(todoTotal),`${todos.succeeded||0} done · ${(todos.running||0)+(todos.starting||0)} running · ${todos.pending||0} pending`,todoBar),
    ovTile("Throughput",`${tp.rate.toFixed(tp.rate<10?1:0)} / h`,tp.partial?"done, extrapolated from a shorter window":"done in the last hour",chartSpark(S.map(s=>s.done||0),{color:chartColors.done,title:"Todos done, cumulative"})),
    ovTile("Latency p90",m.latency?.count?chartDur(m.latency.p90):"n/a",m.latency?.count?`p50 ${chartDur(m.latency.p50)} · ${m.latency.count} finished`:"no finished todo yet",chartSpark(p90s,{color:chartColors.blocked,title:"Rolling p90 of the last 20 attempt durations"})),
    ovTile("Failure rate",`${Math.round(rate*100)} %`,`${t.failed||0} failed of ${finished} finished`,chartSpark(S.map(s=>{const f=(s.done||0)+(s.failed||0);return f?(s.failed||0)/f:0}),{color:chartColors.failed,max:1,title:"Failure rate over time"})),
    ovTile("Workers busy",`${busy} of ${m.workers||0}`,`${Math.round((m.utilisation||0)*100)} % utilisation`,chartSpark(S.map(s=>s.active||0),{max:m.workers||undefined,title:"Busy workers over time"})),
    ovTile("Retries",String(t.retries||0),`${count(atts.filter(a=>a.retried).length,"retried attempt")} loaded`,chartSpark(S.map(s=>s.retries||0),{color:chartColors.retries,title:"Retries, cumulative"}))
  ].join("");
  // Live journal ticker, newest on top.
  const ticker=mxJournal.entries.slice(-15).reverse().map(e=>`<li><a href="${esc(hash("history","all",String(e.rev)))}"><code>${e.rev}</code><time>${esc(stamp(e.at))}</time><span class="ov-kind">${esc(e.kind)}</span><span class="ov-what">${esc(e.mission||"")}${e.action?` / <code>${esc(e.action)}</code>`:""}${e.to?` ${e.from?esc(e.from)+" → ":""}<b>${esc(e.to)}</b>`:""}${e.error?` <span class="ov-err">${esc(e.error.slice(0,80))}</span>`:""}</span></a></li>`).join("");
  const tickerBody=ticker?`<ol class="ov-ticker">${ticker}</ol>`:empty(mxJournal.error?`The journal did not answer (${mxJournal.error}).`:"The journal is empty: no mission has been created yet.");
  // Attempts running now.
  const running=atts.filter(a=>a.outcome==="running").sort((a,b)=>(b.duration_seconds||0)-(a.duration_seconds||0));
  const runBody=running.length?`<ul class="ov-running">${running.map(a=>`<li>${routeLink(["todo",a.mission,a.action],`<span class="dot green"></span><span><strong>${esc(model.missions.get(a.mission)?.frames.get(a.action)?.title||a.action)}</strong><small>${esc(a.mission)} / ${esc(a.action)} · attempt ${a.n}</small></span>`,"ov-run")}${a.worker?routeLink(["worker",a.worker],esc(a.worker),"ov-worker"):`<span class="muted">no worker</span>`}<time title="Running for ${esc(chartDur(a.duration_seconds))}">${esc(chartDur(a.duration_seconds))}</time></li>`).join("")}</ul>`:empty(attErr&&!insight.data.attempts?`The attempts route did not answer (${attErr}).`:"No attempt is running: every worker is idle.");
  return head+`<div class="ov-tiles">${tiles}</div><div class="ov-grid"><div>`+
    `<section class="panel">${panelHead("active","Running now",`<span class="count-pill">${running.length}</span>`)}${runBody}</section>`+
    `<section class="panel">${panelHead("roadmap","Roadmap",routeLink(["graph"],"Open the explorer","text-link"))}<div class="ov-mini-wrap">${ovMini()}</div></section></div>`+
    `<section class="panel">${panelHead("history","Journal",routeLink(["history"],"All entries","text-link"))}${tickerBody}</section></div>`;
}

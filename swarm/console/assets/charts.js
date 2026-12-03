// Hand-rolled SVG charts for the Metrics and Overview views: a line or bar
// chart over a shared time axis, stacked areas, step lines, sparklines and
// small helpers. Every chart scales by its viewBox (width:100%).
const chartColors={open:"#9aab9d",pending:"#9aab9d",starting:"#7fb98f",running:"#3f8f5d",active:"#3f8f5d",succeeded:"#215e42",done:"#215e42",failed:"#b4492c",blocked:"#c08a2e",waiting:"#d6a74a",retries:"#c08a2e",utilisation:"#3f8f5d",throughput:"#215e42",cancelled:"#8a978d",timed_out:"#7d5ba6",retried:"#c08a2e",dropped:"#a07a70",queue:"#9aab9d"};
// Outcome colours of an attempt, in legend order.
const outcomeColors={running:chartColors.running,waiting:chartColors.waiting,succeeded:chartColors.succeeded,failed:chartColors.failed,cancelled:chartColors.cancelled,timed_out:chartColors.timed_out};
// Fixed-order categorical hues for entities without a state (missions, workers).
const chartSeries=["#2f6db3","#c0762e","#3f8f5d","#8c5a9e","#b4492c","#3d9a96","#7a7f2a","#a0527a"];
function niceMax(v){
  if(!(v>0))return 1;
  const p=10**Math.floor(Math.log10(v)),n=v/p;
  return (n<=1?1:n<=2?2:n<=5?5:10)*p;
}
const chartClock=t=>Number.isFinite(t)?new Date(t).toISOString().slice(11,19):"n/a";
// chartDur formats seconds as "4.2 s", "3m 05s" or "1h 02m".
function chartDur(s){
  if(!(s>=0))return "n/a";
  if(s<60)return (s<10?s.toFixed(1):String(Math.round(s)))+" s";
  if(s<3600)return Math.floor(s/60)+"m "+String(Math.floor(s%60)).padStart(2,"0")+"s";
  return Math.floor(s/3600)+"h "+String(Math.floor(s%3600/60)).padStart(2,"0")+"m";
}
function chartQuantile(sorted,q){
  if(!sorted.length)return 0;
  const i=(sorted.length-1)*q,lo=Math.floor(i),hi=Math.ceil(i);
  return sorted[lo]+(sorted[hi]-sorted[lo])*(i-lo);
}
const chartEmpty=why=>`<p class="empty chart-empty">${esc(why)}</p>`;
const chartLegend=items=>`<figcaption class="legend">${items.map(([name,color,value])=>`<span><i style="background:${color}"></i>${esc(name)}${value!==undefined?` <b>${esc(value)}</b>`:""}</span>`).join("")}</figcaption>`;
// chartTimeAxis draws ticks and HH:MM:SS labels between x0 and x1 at baseline y.
function chartTimeAxis(t0,t1,x0,x1,y,ticks=4){
  let s=`<line class="axis" x1="${x0}" x2="${x1}" y1="${y}" y2="${y}"/>`;
  for(let i=0;i<=ticks;i++){
    const xx=x0+(x1-x0)*i/ticks,t=t0+(t1-t0)*i/ticks;
    s+=`<line class="axis" x1="${xx}" x2="${xx}" y1="${y}" y2="${y+4}"/><text x="${xx}" y="${y+16}" text-anchor="${i===0?"start":i===ticks?"end":"middle"}">${chartClock(t)}</text>`;
  }
  return s;
}
function timeChart({times,series,bars=false,height=190,max,format=v=>String(Math.round(v*100)/100),label=""}){
  const W=640,H=height,L=42,R=12,T=12,B=26,w=W-L-R,h=H-T-B;
  if(!times.length)return `<p class="empty">No sample yet: the series fills as the journal grows.</p>`;
  const top=max??niceMax(Math.max(0,...series.flatMap(s=>s.values)));
  const t0=times[0],t1=times[times.length-1],span=Math.max(1,t1-t0);
  const x=t=>L+(times.length===1?w/2:(t-t0)/span*w),y=v=>T+h-(Math.min(v,top)/top)*h;
  let grid="";
  for(const f of [0,.5,1]){
    const v=top*f,yy=y(v);
    grid+=`<line x1="${L}" x2="${W-R}" y1="${yy}" y2="${yy}" class="grid"/><text x="${L-6}" y="${yy+4}" text-anchor="end">${esc(format(v))}</text>`;
  }
  const clock=chartClock;
  grid+=`<text x="${L}" y="${H-6}">${clock(t0)}</text><text x="${W-R}" y="${H-6}" text-anchor="end">${clock(t1)}</text>`;
  let marks="";
  if(bars){
    const bw=Math.max(2,Math.min(14,w/times.length-2));
    series.forEach((s,si)=>s.values.forEach((v,i)=>{if(v>0)marks+=`<rect x="${x(times[i])-bw/2+si*bw/series.length}" y="${y(v)}" width="${bw/series.length}" height="${T+h-y(v)}" fill="${s.color}"><title>${esc(s.name)}: ${esc(format(v))} at ${clock(times[i])}</title></rect>`;}));
  }else{
    for(const s of series){
      const pts=s.values.map((v,i)=>`${x(times[i]).toFixed(1)},${y(v).toFixed(1)}`);
      marks+=`<polyline fill="none" stroke="${s.color}" stroke-width="2" stroke-linejoin="round" points="${pts.join(" ")}"><title>${esc(s.name)}</title></polyline>`;
      const last=s.values.length-1;
      marks+=`<circle cx="${x(times[last])}" cy="${y(s.values[last])}" r="3" fill="${s.color}"><title>${esc(s.name)}: ${esc(format(s.values[last]))}</title></circle>`;
    }
  }
  const legend=series.map(s=>`<span><i style="background:${s.color}"></i>${esc(s.name)} <b>${esc(format(s.values[s.values.length-1]??0))}</b></span>`).join("");
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(label)}">${grid}${marks}</svg><figcaption class="legend">${legend}</figcaption></figure>`;
}
// chartSpark is a tiny line with a light area under it; values are downsampled
// to at most 120 points. max fixes the top of the scale.
function chartSpark(values,{color=chartColors.running,max,title=""}={}){
  const W=120,H=30;
  let v=values.filter(Number.isFinite);
  if(v.length>120){const k=Math.ceil(v.length/120);v=v.filter((_,i)=>i%k===0||i===v.length-1);}
  if(v.length<2)return `<svg class="spark" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" aria-hidden="true"><line class="spark-base" x1="0" x2="${W}" y1="${H-1}" y2="${H-1}"/></svg>`;
  const top=max??Math.max(...v),lo=Math.min(0,...v),span=(top-lo)||1;
  const pts=v.map((n,i)=>`${(i/(v.length-1)*W).toFixed(1)},${(H-2-(Math.min(n,top)-lo)/span*(H-4)).toFixed(1)}`);
  return `<svg class="spark" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="${esc(title)}"><title>${esc(title)}</title><polygon points="0,${H} ${pts.join(" ")} ${W},${H}" fill="${color}" fill-opacity=".14"/><polyline points="${pts.join(" ")}" fill="none" stroke="${color}" stroke-width="1.6" vector-effect="non-scaling-stroke" stroke-linejoin="round"/></svg>`;
}
// chartStackBar is one horizontal bar split by [{name,value,color}].
function chartStackBar(parts,label=""){
  const total=parts.reduce((a,p)=>a+p.value,0);
  if(!total)return `<svg class="stackbar" viewBox="0 0 100 8" preserveAspectRatio="none" role="img" aria-label="${esc(label)}: none yet"><title>${esc(label)}: none yet</title><rect width="100" height="8" class="stack-empty"/></svg>`;
  let x=0;
  const rects=parts.filter(p=>p.value>0).map(p=>{const w=p.value/total*100,r=`<rect x="${x}" y="0" width="${Math.max(0,w-.6)}" height="8" fill="${p.color}"><title>${esc(p.name)}: ${p.value} of ${total}</title></rect>`;x+=w;return r}).join("");
  return `<svg class="stackbar" viewBox="0 0 100 8" preserveAspectRatio="none" role="img" aria-label="${esc(label)}">${rects}</svg>`;
}
// chartStackArea stacks series (first at the bottom) over shared times.
function chartStackArea({times,series,height=200,label="",empty="No sample in this range."}){
  if(!times.length)return chartEmpty(empty);
  if(times.length===1){times=[times[0]-1000,times[0]];series=series.map(s=>({...s,values:[s.values[0],s.values[0]]}));}
  const W=640,H=height,L=42,R=12,T=12,B=26,w=W-L-R,h=H-T-B;
  const cum=[];series.forEach((s,k)=>cum.push(s.values.map((v,i)=>(k?cum[k-1][i]:0)+(v||0))));
  const top=niceMax(Math.max(1,...cum[cum.length-1]));
  const t0=times[0],t1=times[times.length-1],span=Math.max(1,t1-t0);
  const x=t=>(L+(t-t0)/span*w).toFixed(1),y=v=>(T+h-v/top*h).toFixed(1);
  let grid="";
  for(const f of [0,.5,1])grid+=`<line x1="${L}" x2="${W-R}" y1="${y(top*f)}" y2="${y(top*f)}" class="grid"/><text x="${L-6}" y="${+y(top*f)+4}" text-anchor="end">${Math.round(top*f)}</text>`;
  const last=times.length-1;
  const areas=series.map((s,k)=>{
    const up=times.map((t,i)=>`${x(t)},${y(cum[k][i])}`),down=times.map((t,i)=>`${x(t)},${y(k?cum[k-1][i]:0)}`).reverse();
    return `<polygon points="${up.join(" ")} ${down.join(" ")}" fill="${s.color}" fill-opacity=".85" stroke="var(--white,#fff)" stroke-width=".6"><title>${esc(s.name)}: ${s.values[last]} now</title></polygon>`;
  }).join("");
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(label)}">${grid}${areas}${chartTimeAxis(t0,t1,L,W-R,T+h)}</svg>${chartLegend(series.map(s=>[s.name,s.color,s.values[last]]).reverse())}</figure>`;
}
// chartLines draws series of [t,v] points over [t0,t1]; step draws a staircase.
function chartLines({series,t0,t1,height=200,label="",step=false,format=v=>String(Math.round(v)),empty="Nothing to draw in this range."}){
  const live=series.filter(s=>s.points.length);
  if(!live.length||!(t1>t0))return chartEmpty(empty);
  const W=640,H=height,L=42,R=12,T=12,B=26,w=W-L-R,h=H-T-B;
  const top=niceMax(Math.max(1,...live.flatMap(s=>s.points.map(p=>p[1]))));
  const x=t=>(L+(Math.min(t1,Math.max(t0,t))-t0)/(t1-t0)*w).toFixed(1),y=v=>(T+h-v/top*h).toFixed(1);
  let grid="";
  for(const f of [0,.5,1])grid+=`<line x1="${L}" x2="${W-R}" y1="${y(top*f)}" y2="${y(top*f)}" class="grid"/><text x="${L-6}" y="${+y(top*f)+4}" text-anchor="end">${esc(format(top*f))}</text>`;
  const marks=live.map(s=>{
    let d="";
    s.points.forEach(([t,v],i)=>{d+=i?(step?`H${x(t)}V${y(v)}`:`L${x(t)} ${y(v)}`):`M${x(t)} ${y(v)}`;});
    const [lt,lv]=s.points[s.points.length-1];
    return `<path d="${d}" fill="none" stroke="${s.color}" stroke-width="2" stroke-linejoin="round"><title>${esc(s.name)}: ${esc(format(lv))} at ${chartClock(lt)}</title></path><circle cx="${x(lt)}" cy="${y(lv)}" r="3.5" fill="${s.color}"><title>${esc(s.name)}: ${esc(format(lv))}</title></circle>`;
  }).join("");
  return `<figure class="chart"><svg viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(label)}">${grid}${marks}${chartTimeAxis(t0,t1,L,W-R,T+h)}</svg>${chartLegend(live.map(s=>[s.name,s.color,format(s.points[s.points.length-1][1])]))}</figure>`;
}

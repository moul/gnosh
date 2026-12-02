// Hand-rolled SVG charts for the Metrics view: a line or bar chart over a
// shared time axis, with a 0..max scale, gridlines and a legend.
const chartColors={open:"#9aab9d",pending:"#9aab9d",starting:"#7fb98f",running:"#3f8f5d",active:"#3f8f5d",succeeded:"#215e42",done:"#215e42",failed:"#b4492c",blocked:"#c08a2e",waiting:"#d6a74a",retries:"#c08a2e",utilisation:"#3f8f5d",throughput:"#215e42"};
function niceMax(v){
  if(!(v>0))return 1;
  const p=10**Math.floor(Math.log10(v)),n=v/p;
  return (n<=1?1:n<=2?2:n<=5?5:10)*p;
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
  const clock=t=>new Date(t).toISOString().slice(11,19);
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

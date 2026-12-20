const $ = id => document.getElementById(id);
const prices = new Intl.NumberFormat(undefined,{maximumFractionDigits:6});
export function setupMarket() {
  const canvas=$("market-trace"),select=$("market-symbol");
  const history=new Map();
  let quotes=[];
  function render() {
    const quote=quotes.find(q=>q.symbol===select.value);
    $("market-empty").hidden=Boolean(quote);
    $("market-chart").hidden=!quote;
    select.hidden=!quote;
    if(!quote) {$("market-heading").textContent="Your watchlist";return;}
    for(const button of $("watchlist").children) button.setAttribute("aria-pressed",String(button.dataset.symbol===quote.symbol));
    $("market-price").textContent=quote.price===null ? "Awaiting a quote" : prices.format(quote.price);
    $("market-heading").textContent=quote.symbol;
    const {firstPrice, points}=history.get(quote.symbol);
    const change=quote.price!==null && points.length>1 && firstPrice!==0 ? 100*(quote.price/firstPrice-1) : null;
    $("market-change").textContent=change===null ? "" : (change>=0?"+":"")+change.toFixed(3)+"% this session";
    $("quote-time").textContent=quote.received_at ? "Received "+new Date(quote.received_at).toLocaleTimeString() : "Waiting for the first live update";
    const rect=canvas.getBoundingClientRect();
    if(!rect.width || !rect.height) return;
    const dpr=window.devicePixelRatio||1;
    canvas.width=rect.width*dpr;canvas.height=rect.height*dpr;
    const g=canvas.getContext("2d");
    g.scale(dpr,dpr);
    g.font="11px DM Sans, sans-serif";g.fillStyle="#516472";
    if(!points.length){g.fillText("Price history begins with the next quote.",16,60);return;}
    const vals=points.map(p=>p.price),min=Math.min(...vals),max=Math.max(...vals);
    const pad=Math.max((max-min)*.14,Math.abs(max)*.00005,.00001);
    const lo=min-pad,hi=max+pad,left=12,right=rect.width-80,top=18,bottom=rect.height-24;
    const begin=points[0].time,end=Math.max(begin+1000,points.at(-1).time);
    const x=p=>left+(right-left)*(p.time-begin)/(end-begin);
    const y=v=>top+(hi-v)/(hi-lo)*(bottom-top);
    for(let i=0;i<4;i++){
      const value=lo+(hi-lo)*i/3;
      g.strokeStyle="#dce2e7";g.lineWidth=1;g.beginPath();g.moveTo(left,y(value));g.lineTo(right,y(value));g.stroke();
      g.fillText(prices.format(value),right+8,y(value)+4);
    }
    g.beginPath();
    points.forEach((p,i)=>{if(i===0)g.moveTo(x(p),y(p.price));else g.lineTo(x(p),y(p.price));});
    g.strokeStyle="#205d88";g.lineWidth=2.4;g.stroke();
    const last=points.at(-1);
    g.beginPath();g.arc(x(last),y(last.price),4,0,2*Math.PI);g.fillStyle="#205d88";g.fill();
    g.fillStyle="#516472";g.fillText(new Date(begin).toLocaleTimeString(),left,rect.height-3);
  }
  select.addEventListener("change",render);
  new ResizeObserver(render).observe(canvas);
  return function update(next) {
    quotes=next;
    const selected=select.value;
    const wanted=new Set(quotes.map(q=>q.symbol));
    for(const symbol of history.keys()) if(!wanted.has(symbol)) history.delete(symbol);
    const membership=quotes.map(q=>q.symbol).join(",");
    if(select.dataset.membership!==membership){
      select.replaceChildren(...quotes.map(q=>new Option(q.symbol,q.symbol)));
      select.dataset.membership=membership;
    }
    if(wanted.has(selected)) select.value=selected;
    for(const button of Array.from($("watchlist").children)) if(!wanted.has(button.dataset.symbol)) button.remove();
    for(const q of quotes){
      const series=history.get(q.symbol)??{firstPrice:null,points:[]};
      const points=series.points;
      if(q.price!==null && q.received_at && points.at(-1)?.time!==Date.parse(q.received_at)){
        series.firstPrice??=q.price;
        points.push({time:Date.parse(q.received_at),price:q.price});
        if(points.length>180) points.shift();
      }
      history.set(q.symbol,series);
      let button=Array.from($("watchlist").children).find(b=>b.dataset.symbol===q.symbol);
      if(!button) {
      button=document.createElement("button");
      button.dataset.symbol=q.symbol;
      button.type="button";
      const symbol=document.createElement("strong"),price=document.createElement("span");
      symbol.textContent=q.symbol;
      button.append(symbol,price);
      button.addEventListener("click",()=>{select.value=q.symbol;render();});
      $("watchlist").append(button);
      }
      button.querySelector("span").textContent=q.price===null?"Awaiting quote":prices.format(q.price);
    }
    render();
  };
}

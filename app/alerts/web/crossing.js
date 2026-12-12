const byId = id => document.getElementById(id);

export function setupCrossing() {
  const target = byId("sample-target");
  const canvas = byId("trace");
  const play = byId("play");
  const list = byId("tick-list");
  let replay;
  let selected = 0;
  let timer;
  let version = 0;
  let points = [];

  function stop() {
    clearInterval(timer);
    timer = undefined;
    play.textContent = "▶ Play replay";
  }

  function draw() {
    if (!replay) return;
    const {width,height} = canvas.getBoundingClientRect();
    if (!width || !height) return;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.round(width*dpr);
    canvas.height = Math.round(height*dpr);
    const g = canvas.getContext("2d");
    if (!g) return;
    g.scale(dpr,dpr);
    const steps = replay.steps;
    const left = 37, right = width - 26;
    const low = Math.min(...steps.map(s=>s.price),replay.threshold)-1;
    const high = Math.max(...steps.map(s=>s.price),replay.threshold)+1;
    const y = price => 10+(high-price)/(high-low)*(height-34);
    points = steps.map((s,i)=>({x:left+i*(right-left)/(steps.length-1),y:y(s.price)}));
    g.font = "11px ui-monospace, monospace";
    g.textAlign = "right";
    for (let price = Math.ceil(low/2)*2; price <= high; price+=2) {
      g.strokeStyle="#31514b";
      g.beginPath(); g.moveTo(left,y(price)); g.lineTo(right,y(price)); g.stroke();
      g.fillStyle="#b5cbc1"; g.fillText(String(price),left-8,y(price)+4);
    }
    const lineY=y(replay.threshold);
    g.setLineDash([4,5]); g.strokeStyle="#e5c684";
    g.beginPath(); g.moveTo(left,lineY); g.lineTo(right,lineY); g.stroke();
    g.setLineDash([]);
    g.beginPath();
    points.forEach((p,i)=>{ if(i===0) g.moveTo(p.x,p.y); else g.lineTo(p.x,p.y); });
    g.strokeStyle="#b4eec8"; g.lineWidth=2.5; g.stroke();
    points.forEach((p,i)=>{
      const fired = Boolean(steps[i].alert_id);
      g.fillStyle=fired?"#d4f389":"#193b32";
      g.strokeStyle=fired?"#d4f389":"#b4eec8"; g.lineWidth=2;
      g.beginPath(); g.arc(p.x,p.y,fired?5.5:4,0,Math.PI*2);g.fill();g.stroke();
      if(i===selected) {
        g.strokeStyle="#fff";g.lineWidth=1.5;
        g.beginPath();g.arc(p.x,p.y,10,0,Math.PI*2);g.stroke();
      }
    });
  }

  function inspect(index) {
    selected=index;
    const step=replay.steps[index], prev=replay.steps[index-1], limit=replay.threshold;
    let title,reason;
    if(step.alert_id) {
      title="Alert fired";
      reason=`Price moved from ${prev.price} to ${step.price}, crossing above ${limit}.`;
    } else if (!prev) {
      title="Baseline recorded";
      reason=`The first price is ${step.price}. A crossing requires a previous price.`;
    } else if(prev.price>limit && step.price<=limit) {
      title="Ready for another crossing";
      reason=`Price returned to ${step.price}. The next move above ${limit} can fire again.`;
    } else if(step.price>limit) {
      title="Still above target";
      reason=`Both ${prev.price} and ${step.price} are above ${limit}. This tick adds no new crossing.`;
    } else {
      title="Waiting for a crossing";
      reason=`Price is ${step.price}. The rule requires a move above ${limit}.`;
    }
    byId("step-title").textContent=`Tick ${step.tick} · ${title}`;
    byId("step-detail").textContent=reason;
    byId("step-id").textContent=step.alert_id ? "Sample alert ID · "+step.alert_id : "";
    Array.from(list.children).forEach((b,i)=>b.setAttribute("aria-pressed",String(i===index)));
    draw();
  }

  async function load() {
    const current=++version;
    stop();
    play.disabled=true;
    try {
      const response = await fetch("/demo/crossing?threshold="+encodeURIComponent(target.value));
      if(!response.ok) throw new Error("Replay unavailable");
      const data=await response.json();
      if(current!==version) return;
      replay=data;
      const count=data.steps.filter(s=>s.alert_id).length;
      byId("sample-count").textContent=`${count} alert${count===1?"":"s"} / ${data.steps.length} ticks`;
      list.replaceChildren(...data.steps.map((s,i)=>{
        const b=document.createElement("button");
        b.type="button";
        const name=document.createElement("small");
        name.textContent="Tick "+s.tick;
        const value=document.createElement("strong"); value.textContent=String(s.price);
        b.append(name,value);
        if (s.alert_id) {b.classList.add("fired"); const tag=document.createElement("span"); tag.textContent="Alert";b.append(tag);}
        b.addEventListener("click",()=>{stop(); inspect(i);});
        return b;
      }));
      play.disabled=false;
      inspect(0);
    } catch {
      if(current!==version) return;
      replay=undefined;
      list.replaceChildren();
      canvas.width=canvas.width;
      byId("step-title").textContent="Couldn’t load the sample";
      byId("step-detail").textContent="Select a threshold to try again.";
      byId("step-id").textContent=byId("sample-count").textContent="";
    }
  }
  target.addEventListener("change",load);
  play.addEventListener("click",()=>{
    if(timer){stop();return;}
    inspect(0);
    play.textContent="Pause replay";
    timer=setInterval(()=>{
      inspect(selected+1);
      if(selected===replay.steps.length-1) stop();
    },1100);
  });
  canvas.addEventListener("click",event=>{
    if(!replay || !points.length) return;
    const x=event.clientX-canvas.getBoundingClientRect().left;
    const nearest=points.reduce((best,p,i)=>Math.abs(p.x-x)<Math.abs(points[best].x-x)?i:best,0);
    stop();inspect(nearest);
  });
  new ResizeObserver(draw).observe(canvas);
  load();
}

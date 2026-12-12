const byId = id => document.getElementById(id);

export function setupCrossing(runPractice) {
  const practice = byId("try-rule");
  let saving = false;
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
    play.textContent = "Play replay";
    play.dataset.playing="false";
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
    const left = 30, right = width - 30;
    const low = Math.min(...steps.map(s=>s.price),replay.threshold)-1;
    const high = Math.max(...steps.map(s=>s.price),replay.threshold)+1;
    const bottom = height-16;
    const y = price => 18+(high-price)/(high-low)*(bottom-18);
    points = steps.map((s,i)=>({x:left+i*(right-left)/(steps.length-1),y:y(s.price)}));
    g.font = "11px ui-monospace, monospace";
    g.textAlign = "right";
    for (let price = Math.ceil(low/2)*2; price <= high; price+=2) {
      g.strokeStyle="#394463"; g.lineWidth=1;
      g.beginPath(); g.moveTo(left,y(price)); g.lineTo(right,y(price)); g.stroke();
      g.fillStyle="#b3c1dc"; g.fillText(String(price),left-6,y(price)+4);
    }
    const path = new Path2D();
    points.forEach((p,i)=>{ if(i===0) path.moveTo(p.x,p.y); else path.lineTo(p.x,p.y); });
    const area = new Path2D(path);
    area.lineTo(right,bottom); area.lineTo(left,bottom); area.closePath();
    const wash=g.createLinearGradient(0,18,0,bottom);
    wash.addColorStop(0,"#9fb7ff48");wash.addColorStop(1,"#809cff04");
    g.fillStyle=wash;g.fill(area);
    const lineY=y(replay.threshold);
    g.setLineDash([5,5]); g.strokeStyle="#ffca76";
    g.beginPath(); g.moveTo(left,lineY); g.lineTo(right,lineY); g.stroke();
    g.setLineDash([]); g.strokeStyle="#b6caff"; g.lineWidth=2.8;g.stroke(path);
    points.forEach((p,i)=>{
      const fired = Boolean(steps[i].alert_id);
      g.beginPath();g.moveTo(p.x,p.y+6);g.lineTo(p.x,bottom);
      g.strokeStyle=i===selected?"#a2afcd":"#465471";g.lineWidth=1;g.setLineDash([2,4]);g.stroke();g.setLineDash([]);
      g.fillStyle=fired?"#ffca76":"#1e2a4a";g.strokeStyle=fired?"#ffca76":"#bdd0ff";g.lineWidth=2;
      g.beginPath();g.arc(p.x,p.y,fired?5:4,0,Math.PI*2);g.fill();g.stroke();
      if (fired) {
        g.fillStyle="#ffe0aa";g.textAlign="center";g.font="600 11px DM Sans, sans-serif";
        g.fillText("Fired",p.x,p.y-13);
      }
      if(i===selected) {
        g.strokeStyle="#fff";g.lineWidth=1.5;
        g.beginPath();g.arc(p.x,p.y,9,0,Math.PI*2);g.stroke();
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
    practice.disabled=true;
    byId("practice-status").textContent="";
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
        if (s.alert_id) {b.classList.add("fired"); b.setAttribute("aria-label", "Tick "+s.tick+", price "+s.price+", alert fired");}
        b.addEventListener("click",()=>{stop(); inspect(i);});
        return b;
      }));
      play.disabled=false;
      practice.disabled=saving;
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
    if(selected===replay.steps.length-1) inspect(0);
    play.dataset.playing="true";
    play.textContent="Pause";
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
  practice.addEventListener("click",async()=>{
    if(saving || !replay) return;
    saving=true;practice.disabled=true;
    const status=byId("practice-status");
    status.classList.remove("error");status.textContent="Sending five sample ticks…";
    try {
      await runPractice(replay);
      status.textContent="Five sample ticks processed. Your rule and any matching alerts are in the workspace.";
    } catch(error) {
      status.classList.add("error");status.textContent=error.message;
    } finally { saving=false;practice.disabled=!replay || play.disabled; }
  });
  document.addEventListener("visibilitychange",()=>{ if(document.hidden) stop(); });
  new ResizeObserver(draw).observe(canvas);
  load();
}

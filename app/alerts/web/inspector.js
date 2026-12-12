const $ = id => document.getElementById(id);
const num = new Intl.NumberFormat(undefined,{maximumFractionDigits:3});
const format = value => value == null ? "—" : num.format(value);
const operator = {gt:">",lt:"<",gte:"≥",lte:"≤",crosses_above:"crosses above",crosses_below:"crosses below"};
function el(tag,text,cls) {
  const node=document.createElement(tag);
  if(text!==undefined) node.textContent=text;
  if(cls) node.className=cls;
  return node;
}
function eventLabel(e) {
  if(e.result==="correction") return "Candle corrected";
  if(e.result==="fired") return "Alert fired";
  if(e.result==="already active") return "Already active";
  if(e.clauses.some(c=>c.status==="waiting")) return "Waiting for data";
  const crossed=e.clauses.some(c=>c.status==="passed" && c.condition.op.startsWith("crosses_"));
  return crossed ? "Crossing blocked" : "Conditions unmet";
}
function drawChart(events,index,threshold) {
  const canvas=$("inspect-chart"), rect=canvas.getBoundingClientRect();
  if(!rect.width || !rect.height) return;
  const dpr=window.devicePixelRatio||1;
  canvas.width=Math.round(rect.width*dpr);canvas.height=Math.round(rect.height*dpr);
  const g=canvas.getContext("2d");
  g.scale(dpr,dpr);
  const pts=events.map((e,i)=>({e,i})).filter(p=>p.e.price!=null);
  if(!pts.length){g.fillStyle="#c2d4db";g.font="14px system-ui";g.fillText("Listening for the first tick…",8,70);return;}
  const values=pts.map(p=>p.e.price);
  const min=Math.min(...values),max=Math.max(...values),pad=Math.max((max-min)*.18,Math.abs(max)*.00005,.001);
  const lo=min-pad,hi=max+pad, left=10,right=rect.width-52,top=13,bottom=rect.height-22;
  const x=i=>left+(right-left)*i/Math.max(1,events.length-1);
  const y=v=>bottom-(v-lo)/(hi-lo)*(bottom-top);
  g.font="10px ui-monospace, monospace";g.lineWidth=1;
  for(let n=0;n<4;n++){
    const v=lo+(hi-lo)*n/3;
    g.strokeStyle="#334756";g.beginPath();g.moveTo(left,y(v));g.lineTo(right,y(v));g.stroke();
    g.fillStyle="#c4d4d7";g.fillText(format(v),right+6,y(v)+3);
  }
  if(threshold!=null && threshold>=lo && threshold<=hi){
    g.setLineDash([4,5]);g.strokeStyle="#f3cb82";g.beginPath();g.moveTo(left,y(threshold));g.lineTo(right,y(threshold));g.stroke();g.setLineDash([]);
  }
  g.beginPath();pts.forEach(({e,i},k)=>k===0?g.moveTo(x(i),y(e.price)):g.lineTo(x(i),y(e.price)));
  g.strokeStyle="#b7eddb";g.lineWidth=2.5;g.stroke();
  g.strokeStyle="#b8c8d0";g.lineWidth=1;g.beginPath();g.moveTo(x(index),top);g.lineTo(x(index),bottom);g.stroke();
  for(const {e,i} of pts){
    g.beginPath();g.arc(x(i),y(e.price),i===index?6:3.5,0,Math.PI*2);
    g.fillStyle=e.result==="fired"?"#7ee8b6":eventLabel(e)==="Crossing blocked"?"#ffbb75":"#c6e6df";g.fill();
    if(i===index){g.strokeStyle="#fff";g.stroke();}
  }
  // Label the two distinct decisions in short captures without crowding long traces.
  if(events.length<=10){
    for(const [i,e] of events.entries()){
      const label=e.result==="correction"?"Revision":e.result==="fired"?"Fired":eventLabel(e)==="Crossing blocked"?"Blocked":"";
      if(!label)continue;
      const px=x(i), py=e.price==null?bottom-6:y(e.price)-11;
      g.font="600 11px system-ui";g.fillStyle=e.result==="fired"?"#a2e8c0":"#f2c88c";
      g.fillText(label,Math.min(right-g.measureText(label).width,Math.max(left,px-14)),Math.max(11,py));
      if(e.result==="correction"){g.beginPath();g.arc(px,bottom,3,0,Math.PI*2);g.fill();}
    }
  }
  g.fillStyle="#c4d4d7";g.font="10px ui-monospace,monospace";g.fillText("Tick 1",left,rect.height-3);
  g.fillText("Event "+events.length,Math.max(left,right-55),rect.height-3);
}
export function setupInspector({root,request,describeRule,operandText,showView,createRule,refreshRules,refreshInbox,editRule}) {
  const key="relay-inspect:"+root;
  let live=sessionStorage.getItem(key)==="live", data, selected=-1, requestID=0, timer, chosen, edit=null, editedSource="", displayed="", follow=true;
  const endpoint=()=>live?root+"/inspection":"/demo/inspection";
  const status=(text)=>{$("inspect-status").textContent=text;};
  function setSource(isLive){
    live=isLive;if(isLive)sessionStorage.setItem(key+":capture","1");sessionStorage.setItem(key,isLive?"live":"demo");
    data=null;selected=-1;follow=true;edit=null;editedSource="";displayed="";
    $("inspect-comparison").replaceChildren();status("");
  }
  function select(index){
    if(!data?.events.length)return;
    selected=Math.min(Math.max(0,index),data.events.length-1);
    follow=false;render();
  }
  function render(){
    const events=data.events, event=events[selected];
    $("inspect-source").textContent=live?(data.symbol.startsWith("EVAL:")?"Practice capture":"Live capture"):"Practice replay";
    $("inspect-instrument").textContent=data.symbol.startsWith("EVAL:")?"Simulated prices":data.symbol;
    $("inspect-title").textContent=data.rule.name;
    $("inspect-expression").textContent=describeRule(data.rule.condition);
    $("inspect-totals").textContent=events.filter(e=>e.price!=null).length+" ticks · "+events.filter(e=>e.result==="fired").length+" fired";
    const options=$("inspect-event");
    if(options.dataset.signature!==events.map(e=>e.at+e.result).join()){
      options.replaceChildren(...events.map((e,i)=>new Option((i+1)+" · "+eventLabel(e)+(e.price==null?"":" · "+format(e.price)),i)));
      options.dataset.signature=events.map(e=>e.at+e.result).join();
    }
    options.value=String(selected);options.disabled=!event;
    $("inspect-prev").disabled=selected<=0;$("inspect-next").disabled=!event||selected>=events.length-1;
    const leafs=events.find(e=>e.clauses)?.clauses??[];
    const target=leafs.find(c=>c.condition.left.price && c.condition.op.startsWith("crosses_") && c.condition.right.value!=null)?.condition.right.value;
    $("inspect-line-label").hidden=target==null;
    if(target!=null)$("inspect-line-label").textContent="Crossing "+format(target);
    drawChart(events,Math.max(0,selected),target);
    const pane=$("inspect-detail");pane.replaceChildren();
    if(!event) pane.append(el("h3","Waiting for a tick"),el("p","The next observed price will appear here with the engine’s decision.","detail"));
    else if(event.result==="correction"){
      pane.append(el("p","Historical update","event-label"),el("h3","A closed candle was revised"));
      for(const r of event.revisions){
        pane.append(el("p",r.interval+" close: "+format(r.from)+" → "+format(r.to),"correction-value"));
        pane.append(el("p",r.decision?"At event "+r.decision+", replaying this interval alone gives “"+r.original+"” originally and “"+r.revised+"” with the revised close.":"The closing tick falls outside this capture.","detail"));
      }
      pane.append(el("p","The original decision and inbox stay as recorded.","detail"));
    } else {
      pane.append(el("p","Event "+(selected+1)+" · "+new Date(event.at).toISOString().slice(11,19)+" UTC","event-label"),el("h3",eventLabel(event)));
      const list=el("ul",undefined,"gates");
      for(const c of event.clauses){
        const row=el("li");const desc=el("div");
        desc.append(el("strong",describeRule(c.condition)));
        const crossing=c.condition.op.startsWith("crosses_");
        const observed=c.status==="waiting"?"Awaiting the required price or closed candles":crossing?(c.condition.right.value!=null?"Observed "+format(c.prior_left)+" → "+format(c.left)+" · Threshold "+format(c.right):"Previous pair "+format(c.prior_left)+" / "+format(c.prior_right)+" → Current pair "+format(c.left)+" / "+format(c.right)):"Observed "+format(c.left)+" · Required "+({gt:"above",lt:"below",gte:"at least",lte:"at most"}[c.condition.op])+" "+format(c.right);
        desc.append(el("small",observed));row.append(desc,el("span",c.status,"gate "+c.status));list.append(row);
      }
      pane.append(list);
      if(event.alert_id)pane.append(el("small",(live?"Inbox receipt ":"Example receipt ")+event.alert_id,"receipt-ref"));
      if(event.result==="already active")pane.append(el("p","The condition stayed true after its previous alert. It re-arms when it becomes false.","detail"));
    }
    const editable=leafs.filter(c=>c.condition.right.value!=null);
    $("compare-panel").hidden=!editable.length;
    const signature=data.rule.rule_id+":"+editable.map(c=>c.path).join(",");
    if(signature!==editedSource && editable.length){
      const picker=$("inspect-clause");
      picker.replaceChildren(...editable.map(c=>new Option(operandText(c.condition.left)+" "+operator[c.condition.op],c.path)));
      picker.value=(editable.find(c=>c.condition.left.indicator)??editable[0]).path;
      const item=editable.find(c=>c.path===picker.value);
      $("inspect-value").value=!live && item.condition.left.indicator?70:item.condition.right.value;
      editedSource=signature;
    }
    if(edit){
      const compared=events.map((e,i)=>({e,i})).filter(({e})=>e.alternative);
      const added=compared.filter(({e})=>e.alternative==="fired" && e.result!=="fired");
      const removed=compared.filter(({e})=>e.alternative!=="fired" && e.result==="fired");
      const summary=$("inspect-comparison");summary.replaceChildren(el("strong",compared.filter(({e})=>e.result==="fired").length+" original → "+compared.filter(({e})=>e.alternative==="fired").length+" proposed alerts"));
      for(const [rows,label] of [[added,"Added"],[removed,"Removed"]]) for(const {i} of rows){
        const btn=el("button",label+" at event "+(i+1));btn.onclick=()=>select(i);summary.append(btn);
      }
      if(!added.length&&!removed.length)summary.append(el("span","Same alerts across these events."));
      const save=el("button","Create rule from comparison");
      save.onclick=()=>{
        const condition=structuredClone(data.rule.condition);
        let leaf=condition;
        for(const branch of edit.path.split(".").slice(1))leaf=(leaf.all??leaf.any)[Number(branch)-1];
        leaf.right={value:Number(edit.threshold)};
        editRule({name:data.rule.name+" (revised)",symbols:live?data.rule.symbols:[],condition});
      };
      summary.append(save);
      summary.append(el("small","Preview only · same starting alert state and observed inputs."));
    }
    $("inspect-resume").hidden=live || !sessionStorage.getItem(key+":capture");
    $("inspect-example").hidden=!live;$("inspect-stop").hidden=!live;$("inspect-practice").hidden=live;
    $("inspect-footnote").textContent=live?(events.length>=data.limit?"Capture complete · 64 events":"Capture open until "+new Date(data.expires).toLocaleTimeString()+" · up to 64 events"):"Seven simulated ticks and one late candle correction.";
  }
  async function load(){
    clearTimeout(timer);
    const id=++requestID, query=edit?"?"+new URLSearchParams(edit):"";
    try{
      const next=await request(endpoint()+query);
      if(id!==requestID)return;
      const version=next.rule.rule_id+":"+next.expires+":"+next.events.length+":"+query;
      if(displayed===version)return;
      displayed=version;data=next;
      if(selected<0)selected=live?data.events.length-1:data.events.findIndex(e=>eventLabel(e)==="Crossing blocked");
      else if(live&&follow)selected=data.events.length-1;
      if(selected<0&&data.events.length)selected=0;
      render();status("");
    }catch(e){
      if(id!==requestID)return;
      if(live && e.message.includes("no active inspection")){sessionStorage.removeItem(key+":capture");setSource(false);await load();status("Capture ended. Showing the practice replay.");return;}
      status(e.message);
    }finally{
      if(id===requestID && live && !$("inspect").hidden && (!data||data.events.length<data.limit))timer=setTimeout(load,2200);
    }
  }
  async function capture(rule,symbol){
    await request(root+"/inspection",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({rule_id:rule.rule_id,symbol})});
    setSource(true);showView("inspect");
  }
  $("inspect-event").onchange=e=>select(Number(e.target.value));
  $("inspect-prev").onclick=()=>select(selected-1);$("inspect-next").onclick=()=>select(selected+1);
  $("inspect-chart").onclick=e=>{
    if(!data?.events.length)return;
    const rect=e.currentTarget.getBoundingClientRect();
    select(Math.round((e.clientX-rect.left-10)/(rect.width-62)*(data.events.length-1)));
  };
  new ResizeObserver(()=>{if(data && !$("inspect").hidden) {const leaf=data.events.find(e=>e.clauses)?.clauses.find(c=>c.condition.left.price && c.condition.op.startsWith("crosses_") && c.condition.right.value!=null);drawChart(data.events,Math.max(0,selected),leaf?.condition.right.value);}}).observe($("inspect-chart"));
  $("inspect-clause").onchange=e=>{
    const c=data.events.find(e=>e.clauses)?.clauses.find(c=>c.path===e.target.value);
    if(c)$("inspect-value").value=c.condition.right.value;
  };
  $("inspect-compare").onsubmit=e=>{e.preventDefault();edit={path:$("inspect-clause").value,threshold:$("inspect-value").value};load();};
  $("inspect-resume").onclick=()=>{setSource(true);load();};
  $("inspect-example").onclick=()=>{setSource(false);load();};
  $("inspect-stop").onclick=async()=>{try{await request(root+"/inspection",{method:"DELETE"});sessionStorage.removeItem(key+":capture");setSource(false);await load();status("Capture ended.");}catch(e){status(e.message);}};
  $("close-inspect-choose").onclick=()=>$("inspect-choose").close();
  $("inspect-choose-form").onsubmit=async e=>{
    e.preventDefault();const rule=chosen,symbol=$("inspect-choose-symbol").value;$("inspect-choose").close();
    try{await capture(rule,symbol);}catch(err){showView("inspect");status(err.message);}
  };
  $("inspect-practice").onclick=async e=>{
    const btn=e.currentTarget;btn.disabled=true;status("Running seven practice ticks…");
    try{
      const symbol="EVAL:RELAY:"+crypto.randomUUID().toUpperCase();
      const rule={name:"Practice breakout · RSI",symbols:[symbol],condition:data.rule.condition};
      const made=await createRule(rule);
      await request(root+"/inspection",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({rule_id:made.rule_id,symbol})});
      const prices=data.events.filter(e=>e.price!=null).map(e=>e.price);
      const start=Math.floor(Date.now()/60000)*60000-(prices.length-1)*60000;
      await request("/eval/ticks",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({ticks:prices.map((price,i)=>({symbol,price,timestamp:new Date(start+i*60000).toISOString()}))})});
      setSource(true);await Promise.all([refreshRules(),refreshInbox(),load()]);status("Practice run complete. The fired event has an inbox receipt.");
    }catch(err){status(err.message+" Check active rules before retrying.");}finally{btn.disabled=false;}
  };
  const wide=window.matchMedia("(min-width: 980px)");
  function layout(inspecting){
    const useRail=wide.matches && inspecting;
    $("compare-rail").hidden=!useRail;
    const parent=useRail ? $("compare-rail") : $("compare-inline");
    if($("compare-panel").parentElement!==parent)parent.append($("compare-panel"));
  }
  wide.addEventListener("change",()=>layout(!$("inspect").hidden));
  return {open:load,layout,choose(rule){
    chosen=rule;
    $("inspect-choose-symbol").replaceChildren(...rule.symbols.map(s=>new Option(s,s)));
    $("inspect-choose").showModal();
  }};
}

const $ = id => document.getElementById(id);
const num = new Intl.NumberFormat(undefined,{maximumFractionDigits:3});
const format = value => value == null ? "—" : num.format(value);
const quoteFormat=new Intl.NumberFormat(undefined,{maximumSignificantDigits:12});
const priceText=value=>value==null?"—":quoteFormat.format(value);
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
function utc(at) {
  return new Date(at).toISOString().slice(11,19);
}
function drawChart(events,index,threshold) {
  const canvas=$("inspect-chart"), {width,height}=canvas.getBoundingClientRect();
  if(!width || !height) return;
  const dpr=window.devicePixelRatio||1;
  canvas.width=Math.round(width*dpr);
  canvas.height=Math.round(height*dpr);
  const g=canvas.getContext("2d");
  g.scale(dpr,dpr);
  const points=events.map((event,i)=>({event,i})).filter(p=>p.event.price!=null);
  if(!points.length) {
    g.font="13px system-ui";g.fillStyle="#526574";
    g.fillText("Waiting for the first observed price",4,height/2);
    return;
  }
  const values=points.map(p=>p.event.price), min=Math.min(...values), max=Math.max(...values);
  const span=Math.max(max-min,Math.abs(max)*.0002,.000001);
  const unit=10**Math.floor(Math.log10(span/3));
  const step=([1,2,2.5,5,10].find(n=>n>=span/(3*unit))||10)*unit;
  const low=Math.floor((min-span*.05)/step)*step, high=Math.ceil((max+span*.05)/step)*step;
  const axis=new Intl.NumberFormat(undefined,{maximumFractionDigits:Math.min(12,Math.max(0,-Math.floor(Math.log10(step))+1))});
  const left=8,top=19,bottom=height-29;
  g.font="11px ui-monospace,monospace";
  const right=width-Math.max(39,g.measureText(axis.format(high)).width+12,g.measureText(axis.format(low)).width+12);
  const x=i=>left+(right-left)*i/Math.max(1,events.length-1);
  const y=v=>bottom-(v-low)/(high-low)*(bottom-top);
  canvas.dataset.plotLeft=String(left);canvas.dataset.plotRight=String(right);
  function line(x1,y1,x2,y2,color,dash=[]) {
    g.setLineDash(dash);g.strokeStyle=color;g.lineWidth=1;
    g.beginPath();g.moveTo(x1,y1);g.lineTo(x2,y2);g.stroke();g.setLineDash([]);
  }
  const levels=Math.round((high-low)/step);
  for(let n=0;n<=levels;n++) {
    const v=low+n*step;
    line(left,y(v),right,y(v),"#dce2e7");
    g.fillStyle="#546574";g.fillText(axis.format(v),right+7,y(v)+4);
  }
  if(threshold!=null && threshold>=low && threshold<=high) line(left,y(threshold),right,y(threshold),"#927143",[6,4]);
  line(x(index),top-5,x(index),bottom,"#688ca5",[2,3]);
  g.beginPath();
  points.forEach(({event,i},k)=>k ? g.lineTo(x(i),y(event.price)) : g.moveTo(x(i),y(event.price)));
  g.strokeStyle="#205d88";g.lineWidth=2.25;g.lineJoin="round";g.stroke();
  for(const {event,i} of points) {
    const fired=event.result==="fired", blocked=eventLabel(event)==="Crossing blocked";
    if(points.length>16 && !(i===index || fired)) continue;
    g.beginPath();g.arc(x(i),y(event.price),i===index?5:3.4,0,Math.PI*2);
    g.fillStyle=fired?"#13744c":blocked?"#a05b26":"#205d88";g.fill();
    g.strokeStyle="white";g.lineWidth=1.4;g.stroke();
    if(i===index){g.beginPath();g.arc(x(i),y(event.price),8,0,Math.PI*2);g.strokeStyle="#608095";g.lineWidth=1;g.stroke();}
    if((blocked||fired) && events.length<=10) {
      const label=fired?"Fired":"Blocked";
      g.font="600 11px system-ui";g.fillStyle=fired?"#14623e":"#874818";
      g.fillText(label,Math.max(left,Math.min(right-g.measureText(label).width,x(i)-16)),Math.max(11,y(event.price)-13));
    }
  }
  // Corrections have an arrival time but no observed tick price.
  events.forEach((event,i)=>{
    if(event.result!=="correction")return;
    line(x(i),bottom-8,x(i),bottom,"#645980");
  });
  g.font="10px ui-monospace,monospace";g.fillStyle="#546574";
  const count=Math.min(events.length,Math.max(2,Math.floor((right-left)/90)));
  for(let n=0;n<count;n++) {
    const i=Math.round(n*(events.length-1)/Math.max(1,count-1));
    const label=utc(events[i].at);
    const offset=Math.max(left,Math.min(right-g.measureText(label).width,x(i)-g.measureText(label).width/2));
    g.fillText(label,offset,height-6);
  }
}
export function setupInspector({root,request,describeRule,operandText,showView,createRule,refreshRules,refreshInbox,editRule}) {
  const key="relay-inspect:"+root;
  let live=sessionStorage.getItem(key)==="live", data, selected=-1, requestID=0, timer, chosen, edit=null, editedSource="", displayed="", follow=true;
  let displayedEdit = null;
  let showingLoadError = false;
  let pendingLoad;
  const endpoint=()=>live?root+"/inspection":"/demo/inspection";
  const status = text => {
    showingLoadError = false;
    $("inspect-status").textContent = text;
  };
  function clearComparison(){
    edit=null;
    displayedEdit=null;
    $("inspect-comparison").replaceChildren();
    ++requestID;
    displayed="";
    if(live && !$("inspect").hidden)load();
  }
  function setSource(isLive){
    live=isLive;if(isLive)sessionStorage.setItem(key+":capture","1");sessionStorage.setItem(key,isLive?"live":"demo");
    data=null;selected=-1;follow=true;edit=null;editedSource="";displayed="";displayedEdit=null;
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
    $("inspect-price").textContent=priceText(event?.price);
    $("inspect-time").textContent=event ? (event.result==="correction"?"Candle correction at ":"Selected at ")+utc(event.at)+" UTC" : "Awaiting a tick";
    $("tape-count").textContent=String(events.length);
    const options=$("inspect-event");
    const eventSignature=JSON.stringify(events.map(e=>[e.at,e.price,eventLabel(e)]));
    if(options.dataset.signature!==eventSignature){
      options.replaceChildren(...events.map((e,i)=>new Option((i+1)+" · "+eventLabel(e)+(e.price==null?"":" · "+priceText(e.price)),i)));
      $("event-rows").replaceChildren(...events.map((item,i)=>{
        const row=el("tr"), price=el("td",priceText(item.price)), action=el("td");
        const button=el("button",eventLabel(item));
        button.type="button";button.dataset.index=String(i);
        button.setAttribute("aria-label","Inspect event "+(i+1)+", "+eventLabel(item));
        if(item.result==="fired")button.className="fired";
        if(eventLabel(item)==="Crossing blocked")button.className="blocked";
        action.append(button);row.append(el("td",utc(item.at)),price,action);
        return row;
      }));
      options.dataset.signature=eventSignature;
    }
    for(const [i,row] of Array.from($("event-rows").rows).entries()){
      const active=i===selected;
      row.classList.toggle("selected",active);
      row.lastElementChild.firstElementChild.setAttribute("aria-pressed",String(active));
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
      $("inspect-original").textContent=format(item.condition.right.value);
      editedSource=signature;
    }
    if(edit && displayedEdit===edit){
      const {path, threshold}=displayedEdit;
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
        for(const branch of path.split(".").slice(1))leaf=(leaf.all??leaf.any)[Number(branch)-1];
        leaf.right={value:Number(threshold)};
        editRule({name:data.rule.name,symbols:live?data.rule.symbols:[],condition});
      };
      summary.append(save);
      summary.append(el("small","Preview only · same starting alert state and observed inputs."));
    }
    $("inspect-resume").hidden=live || !sessionStorage.getItem(key+":capture");
    $("inspect-example").hidden=!live;$("inspect-stop").hidden=!live;$("inspect-practice").hidden=live;
    $("inspect-footnote").textContent=live?(events.length>=data.limit?"Capture complete · 64 events":"Capture open until "+new Date(data.expires).toLocaleTimeString()+" · up to 64 events"):"Seven simulated ticks and one late candle correction.";
  }
  function cancelLoad(){
    clearTimeout(timer);
    pendingLoad?.abort();
  }
  async function load(){
    cancelLoad();
    const controller=new AbortController();
    pendingLoad=controller;
    const deadline=setTimeout(()=>controller.abort(),8000);
    const requestedEdit=edit;
    const id=++requestID, query=requestedEdit?"?"+new URLSearchParams(requestedEdit):"";
    try{
      const next=await request(endpoint()+query,{signal:controller.signal});
      if(id!==requestID)return;
      const version=next.rule.rule_id+":"+next.expires+":"+next.events.length+":"+query;
      if(displayed===version && displayedEdit===requestedEdit){
        if (showingLoadError) status("");
        return;
      }
      displayed=version;data=next;displayedEdit=requestedEdit;
      if(selected<0)selected=live?data.events.length-1:data.events.findIndex(e=>eventLabel(e)==="Crossing blocked");
      else if(live&&follow)selected=data.events.length-1;
      if(selected<0&&data.events.length)selected=0;
      render();status("");
    }catch(e){
      if(id!==requestID)return;
      if(live && e.message.includes("no active inspection")){sessionStorage.removeItem(key+":capture");setSource(false);await load();status("Capture ended. Showing the practice replay.");return;}
      status(controller.signal.aborted?"Inspection request timed out.":e.message);
      showingLoadError = true;
    }finally{
      clearTimeout(deadline);
      if(pendingLoad===controller)pendingLoad=undefined;
      if(id===requestID && live && !$("inspect").hidden && (!data||data.events.length<data.limit))timer=setTimeout(load,2200);
    }
  }
  async function capture(rule,symbol){
    await request(root+"/inspection",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({rule_id:rule.rule_id,symbol})});
    setSource(true);showView("inspect");
  }
  $("event-rows").onclick=e=>{
    const row=e.target.closest("tr");
    if(row)select(row.sectionRowIndex);
  };
  const tape=$("event-tape");
  const narrow=matchMedia("(max-width: 740px)");
  tape.open=!narrow.matches;
  narrow.addEventListener("change",e=>{tape.open=!e.matches;});
  $("inspect-event").onchange=e=>select(Number(e.target.value));
  $("inspect-prev").onclick=()=>select(selected-1);$("inspect-next").onclick=()=>select(selected+1);
  $("inspect-chart").onclick=e=>{
    if(!data?.events.length)return;
    const rect=e.currentTarget.getBoundingClientRect();
    const {plotLeft,plotRight}=e.currentTarget.dataset;
    select(Math.round((e.clientX-rect.left-Number(plotLeft))/(Number(plotRight)-Number(plotLeft))*(data.events.length-1)));
  };
  new ResizeObserver(()=>{if(data && !$("inspect").hidden) {const leaf=data.events.find(e=>e.clauses)?.clauses.find(c=>c.condition.left.price && c.condition.op.startsWith("crosses_") && c.condition.right.value!=null);drawChart(data.events,Math.max(0,selected),leaf?.condition.right.value);}}).observe($("inspect-chart"));
  $("inspect-value").addEventListener("input",clearComparison);
  $("inspect-clause").onchange=e=>{
    clearComparison();
    const c=data.events.find(e=>e.clauses)?.clauses.find(c=>c.path===e.target.value);
    if(c){
      $("inspect-original").textContent=format(c.condition.right.value);
      $("inspect-value").value=c.condition.right.value;
    }
  };
  $("inspect-compare").onsubmit=e=>{
    e.preventDefault();
    edit={path:$("inspect-clause").value,threshold:$("inspect-value").value};
    $("inspect-comparison").replaceChildren();
    load();
  };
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
  return {open:load,close(){++requestID;cancelLoad();},choose(rule){
    chosen=rule;
    $("inspect-choose-symbol").replaceChildren(...rule.symbols.map(s=>new Option(s,s)));
    $("inspect-choose").showModal();
  }};
}

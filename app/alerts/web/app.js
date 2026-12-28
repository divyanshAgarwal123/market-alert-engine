import {setupBuilder} from "/builder.js";
import {setupCrossing} from "/crossing.js";
import {setupInspector} from "/inspector.js";
import {setupMarket} from "/market.js";
const $ = id => document.getElementById(id);
let trader = localStorage.getItem("market-alerts-trader");
if (!trader) {
  trader = "trader-" + crypto.randomUUID();
  localStorage.setItem("market-alerts-trader", trader);
}
const root = "/users/" + encodeURIComponent(trader);
const describe = {gt:"above", gte:"at or above", lt:"below", lte:"at or below", crosses_above:"crosses above", crosses_below:"crosses below"};
const number = new Intl.NumberFormat(undefined, {maximumFractionDigits: 8});

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function operandText(operand) {
  if ("value" in operand) return number.format(operand.value);
  if ("price" in operand) return "price";
  if ("field" in operand) return ({"earnings.earnings.0.surprise_prc":"Earnings surprise (%)","earnings.earnings.0.eps_actual":"Actual EPS","statistics.valuations_metrics.trailing_pe":"Trailing P/E"})[operand.field] ?? operand.field;
  const indicator = operand.indicator;
  const line=indicator.output ?? indicator.component;
  return indicator.name.toUpperCase() + "(" + [line,indicator.time_period,indicator.interval].filter(Boolean).join(", ") + ")";
}

function describeRule(rule) {
  if (rule.news) return "New company press release";
  if (rule.all) return "(" + rule.all.map(describeRule).join(" AND ") + ")";
  if (rule.any) return "(" + rule.any.map(describeRule).join(" OR ") + ")";
  return operandText(rule.left) + " " + describe[rule.op] + " " + operandText(rule.right);
}

async function request(path, options = {}) {
  const response = await fetch(path, options);
  if (response.status === 204) return null;
  const body = await response.json();
  if (!response.ok) throw new Error(body.error || "The request failed");
  return body;
}

function message(node, text, error = false) {
  node.textContent = text;
  node.classList.toggle("error", error);
}

const builder = setupBuilder();
const updateMarket=setupMarket();
let latestQuotes=[];
setupCrossing(runPractice);
const editor = $("editor");
function openEditor() {
  message($("form-status"),"");
  editor.showModal();
  $("name").focus();
}
$("new-rule").addEventListener("click",openEditor);
$("manage-create").addEventListener("click",openEditor);
$("watch-market").addEventListener("click",()=>loadTemplate("price"));
$("close-receipt").addEventListener("click",()=>$("receipt").close());
let view;
function showView(next) {
  view=next;
  for(const [name,panel] of [["inspect","inspect"],["market","market"],["replay","sample"]]){
    $(panel).hidden=view!==name;
    $("show-"+name).setAttribute("aria-pressed",String(view===name));
  }
  document.querySelector(".starters").hidden=view==="replay";

  if(view==="inspect") inspector.open();
  else inspector.close();
}
const inspector=setupInspector({root,request,describeRule,operandText,showView,createRule,refreshRules,refreshInbox,editRule(rule){
  builder.load({...rule, name: derivedRuleName(rule.name, "", " (revised)")}, true);
  openEditor();
}});
for(const name of ["inspect","market","replay"]) $("show-"+name).addEventListener("click",()=>showView(name));
showView(location.hash==="#market" ? "market" : "inspect");
function loadTemplate(kind) {
  const current=latestQuotes.find(q=>q.symbol==="BTC/USD")?.price;
  const templates={
    price:{name:"BTC price crossing",symbols:["BTC/USD"],condition:{left:{price:{}},op:"crosses_above",right:{value:current ? Number((current*1.001).toPrecision(7)) : 95000}}},
    rsi:{name:"AAPL daily RSI below 30",symbols:["AAPL"],condition:{left:{indicator:{name:"rsi",interval:"1day",time_period:14}},op:"lt",right:{value:30}}},
    earnings:{name:"AAPL earnings surprise above 5%",symbols:["AAPL"],condition:{left:{field:"earnings.earnings.0.surprise_prc"},op:"gt",right:{value:5}}},
    news:{name:"AAPL company releases",symbols:["AAPL"],condition:{news:{}}}
  };
  builder.load(templates[kind]);openEditor();
}
document.querySelectorAll("[data-template]").forEach(button=>button.addEventListener("click",()=>loadTemplate(button.dataset.template)));
$("workspace-search").addEventListener("input",()=>{renderRules();renderInbox(true);});
$("feed-filter").addEventListener("change",()=>{renderRules();renderInbox(true);});
function matches(symbols,text) {
  const mode=$("feed-filter").value;
  const practice=symbols.every(symbol=>symbol.startsWith("EVAL:"));
  return (mode==="all" || (mode==="practice")===practice) && text.toLowerCase().includes($("workspace-search").value.trim().toLowerCase());
}
$("cancel-rule").addEventListener("click",()=>editor.close());
$("close-history").addEventListener("click",()=>$("replay-panel").close());

async function createRule(rule) {
  const created = await request(root+"/rules",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(rule)});
  rulesRevision += 1;
  return created;
}

async function runPractice(sample) {
  const symbol = "EVAL:RELAY:"+trader.replace(/^trader-/,"").toUpperCase()+":"+sample.threshold;
  const name = "Sample crossing above "+sample.threshold;
  await refreshRules();
  if (!Array.from(rulesById.values()).some(rule=>rule.symbols.includes(symbol) && rule.name===name)) {
    await createRule({name,symbols:[symbol],condition:{left:{price:{}},op:"crosses_above",right:{value:sample.threshold}}});
    await refreshRules();
  }
  const end = Date.now();
  const ticks = sample.steps.map((s,i)=>({symbol,price:s.price,timestamp:new Date(end+i-sample.steps.length+1).toISOString()}));
  await request("/eval/ticks",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({ticks})});
  await refreshInbox();
}

function symbolLabel(symbol) {
  return symbol.startsWith("EVAL:RELAY:") ? "Practice feed" : symbol;
}
function emptyState(title, detail) {
  const item=element("li",undefined,"empty");
  item.append(element("strong",title),element("span",detail));
  return item;
}

$("rule-form").addEventListener("submit", async event => {
  event.preventDefault();
  const status = $("form-status");
  const submit=event.submitter ?? $("rule-form").querySelector('button[type="submit"]');
  if(submit.disabled) return;
  submit.disabled=true;
  try {
    const selected = builder.read();
    const symbols = $("symbols").value.split(",").map(value => value.trim()).filter(Boolean);
    await createRule({name:$("name").value,symbols,condition:selected});
    message($("workspace-status"), "Activated "+$("name").value+".");
    $("name").value = "";
    editor.close();
    await refreshRuleList();
  } catch (error) {
    message(editor.open ? status : $("workspace-status"), error.message, true);
  } finally { submit.disabled=false; }
});

let rulesById = new Map();
let rulesRevision = 0;
let visibleRuleRevision = -1;
async function refreshRules(options) {
  const revision = rulesRevision;
  const {rules} = await request(root + "/rules", options);
  if (revision !== rulesRevision) return;
  rulesById = new Map(rules.map(rule => [rule.rule_id, rule]));
  visibleRuleRevision = revision;
  $("rule-count").textContent = number.format(rules.length);
  renderRules();
  renderInbox(true);
}

async function refreshRuleList(options) {
  try {
    await refreshRules(options);
  } catch {
    if (visibleRuleRevision < 0) {
      $("rules").replaceChildren(emptyState("Couldn’t load rules", "Trying again automatically."));
    }
  }
}
function renderRules() {
  const all=Array.from(rulesById.values());
  const filtered=all.filter(rule=>matches(rule.symbols,rule.name+" "+rule.symbols.join(" ")+" "+describeRule(rule.condition)));
  $("rules").replaceChildren(...filtered.map(ruleRow));
  if (!filtered.length) $("rules").append(emptyState(all.length ? "No matching rules" : "No rules yet",all.length ? "Try another search or activity filter." : "Use Add rule to start monitoring a symbol."));
}

function supportsDaily(condition) {
  const children = condition.all ?? condition.any;
  if (children) return children.every(supportsDaily);
  return !condition.news && [condition.left,condition.right].every(op => !op?.indicator || op.indicator.interval === "1day");
}

function derivedRuleName(name, prefix, suffix = "") {
  // The rules API limits UTF-8 bytes. encodeInto stops before splitting a character.
  const remaining = new Uint8Array(240 - prefix.length - suffix.length);
  const {read} = new TextEncoder().encodeInto(name, remaining);
  return prefix + name.slice(0, read).trimEnd() + suffix;
}

function ruleRow(rule) {
  const row = element("li", undefined, "list-item");
  const info = element("div");
  info.append(element("strong",rule.name), element("p",rule.symbols.map(symbolLabel).join(", ") + " · " + describeRule(rule.condition),"detail"));
  const actions = element("div",undefined,"actions");
  const backtest = element("button","Backtest");
  backtest.addEventListener("click", () => runBacktest(rule));
  const remove = element("button","Delete");
  remove.setAttribute("aria-label","Delete " + rule.name);
  remove.addEventListener("click", async () => {
    remove.disabled = true;
    try {
      await request(root + "/rules/" + rule.rule_id, {method:"DELETE"});
      rulesRevision += 1;
      await refreshRuleList();
    } catch (error) {
      remove.disabled = false;
      message($("workspace-status"), error.message, true);
    }
  });
  if (supportsDaily(rule.condition) && rule.symbols.every(symbol => !symbol.startsWith("EVAL:"))) actions.append(backtest);
  const streamable = condition => {
    const children=condition.all ?? condition.any;
    return children ? children.every(streamable) : !condition.news && [condition.left,condition.right].every(o=>!o.field && o.indicator?.interval!=="1day");
  };
  if(streamable(rule.condition)){
    const inspect=element("button","Inspect");
    inspect.addEventListener("click",()=>inspector.choose(rule));
    actions.prepend(inspect);
  }
  const duplicate=element("button","Duplicate");
  duplicate.setAttribute("aria-label","Duplicate "+rule.name);
  duplicate.addEventListener("click", () => {
    builder.load({...rule, name: derivedRuleName(rule.name, "Copy of ")}, true);
    openEditor();
  });
  actions.append(duplicate,remove);
  row.append(info,actions);
  return row;
}

let activeBacktest;
const backtestPanel = $("replay-panel");
backtestPanel.addEventListener("close", () => {
  if (!backtestPanel.open) activeBacktest?.abort();
});

async function runBacktest(rule) {
  activeBacktest?.abort();
  const controller = new AbortController();
  activeBacktest = controller;
  $("backtest-title").textContent=rule.name;
  if (!backtestPanel.open) backtestPanel.showModal();
  const pane = $("backtest");
  message(pane,"Loading closed daily candles…");
  try {
    const {alerts} = await request(root + "/rules/" + rule.rule_id + "/backtest?days=30", {signal: controller.signal});
    if (controller.signal.aborted || activeBacktest !== controller) return;
    const counts = new Map(rule.symbols.map(symbol => [symbol, 0]));
    for (const alert of alerts) counts.set(alert.symbol, (counts.get(alert.symbol) ?? 0) + 1);
    const comparison = element("p",Array.from(counts, ([symbol, count]) => symbol + ": " + count).join(" · "),"detail");
    const history = element("ol");
    for (const alert of alerts.toReversed().slice(0, 20)) {
      history.append(element("li",alert.triggered_at + " · " + alert.symbol,"list-item numeric"));
    }
    pane.classList.remove("error");
    pane.replaceChildren(comparison,history);
    if (!alerts.length) pane.append(element("p","No matching transitions in the last 30 trading days.","empty"));
  } catch (error) {
    if (!controller.signal.aborted && activeBacktest === controller) message(pane,error.message,true);
  } finally {
    if (activeBacktest === controller) activeBacktest = undefined;
  }
}

const flow = $("flow");
let previousSample;
let rates = [];
function drawFlow() {
  const {width,height}=flow.getBoundingClientRect();
  if (!width || !height) return;
  const scale=window.devicePixelRatio||1;
  flow.width=Math.round(width*scale);flow.height=Math.round(height*scale);
  const g=flow.getContext("2d");
  if (!g) return;
  g.scale(scale,scale);
  const now=performance.now();
  const maximum=Math.max(1,...rates.map(p=>p.rate));
  g.strokeStyle="#cad3e3";g.beginPath();g.moveTo(0,height-3);g.lineTo(width,height-3);g.stroke();
  g.beginPath();
  for (const point of rates) {
    const x=width*(1-(now-point.time)/60000);
    const y=height-4-(height-11)*point.rate/maximum;
    if (point.start) g.moveTo(x,y); else g.lineTo(x,y);
    g.fillStyle="#205d88";g.fillRect(x-1,y-1,2,2);
  }
  g.strokeStyle="#205d88";g.lineWidth=2;g.stroke();
}
function updateFlow(status) {
  const time=performance.now(), total=status.ticks_processed;
  if (!previousSample || total<previousSample.total) {
    rates=[];$("tick-rate").textContent="—";$("flow-status").textContent="Collecting samples…";
  } else if(time-previousSample.time<700) {
    return;
  } else {
    const interval=time-previousSample.time;
    const rate=(total-previousSample.total)*1000/interval;
    rates=rates.filter(point=>time-point.time<=60000);
    if(interval<=7000) {
      rates.push({time,rate,start:rates.length===0 || previousSample.gap});
      $("tick-rate").textContent=rate.toFixed(1);
      $("flow-status").textContent="Live and evaluation ticks";
    } else {
      $("tick-rate").textContent="—";$("flow-status").textContent="Resuming measurements…";
    }
    previousSample={total,time,gap:interval>7000};
    drawFlow();return;
  }
  previousSample={total,time,gap:true};drawFlow();
}
new ResizeObserver(drawFlow).observe(flow);
let lastSignature = null;
let cachedAlerts=[];
async function refreshInbox(options) {
  const recent = new Date(Date.now()-7*24*3600*1000).toISOString();
  const {alerts} = await request(root + "/alerts?since=" + encodeURIComponent(recent), options);
  $("alert-count").textContent = number.format(alerts.length);
  cachedAlerts = alerts;
  renderInbox();
}

async function refreshFeed(options) {
  const status = await request("/status", options);
  $("feed-status").textContent = status.feed?.connected ? "Feed connected" : status.feed?.configured ? "Awaiting feed" : "Feed offline";
  $("feed-status").dataset.online=String(Boolean(status.feed?.connected));
  $("feed-count").textContent=number.format(status.ticks_processed);
  updateFlow(status);
}

async function refreshQuotes(options) {
  const {quotes} = await request(root + "/quotes", options);
  latestQuotes = quotes;
  updateMarket(quotes);
}
function renderInbox(force=false) {
  const alerts=cachedAlerts.filter(alert=>matches([alert.symbol],alert.symbol+" "+(rulesById.get(alert.rule_id)?.name??"")+" "+(alert.news?.title??"")));
  const signature = alerts.map(alert => alert.alert_id).join(",");
  if (!force && signature === lastSignature) return;
  lastSignature = signature;
  const inbox = $("inbox");
  inbox.replaceChildren(...alerts.toReversed().slice(0,50).map(alert => {
    const row = element("li",undefined,"list-item");
    const data = element("div");
    const seenPrice = alert.values?.price;
    const description = (rulesById.get(alert.rule_id)?.name ?? alert.symbol) + (seenPrice === undefined ? "" : " · " + number.format(seenPrice));
    data.append(element("strong",alert.news?.title ?? description),element("p",symbolLabel(alert.symbol) + " · " + new Date(alert.triggered_at).toLocaleString(),"detail numeric"));
    const open=element("button",undefined,"alert-open");
    open.append(data,element("span","View receipt ↗","detail"));
    open.addEventListener("click",()=>openReceipt(alert));
    row.append(open);
    return row;
  }));
  if (!alerts.length) inbox.append(emptyState(cachedAlerts.length ? "No matching alerts" : "No alerts in the last 7 days",cachedAlerts.length ? "Try another search or activity filter." : "Receipts appear here when a rule fires."));
}

function openReceipt(alert) {
  $("receipt-title").textContent=rulesById.get(alert.rule_id)?.name ?? alert.symbol;
  const body=$("receipt-body"), fields=element("dl");
  const add=(key,value)=>fields.append(element("dt",key),element("dd",value,"numeric"));
  add("Symbol",symbolLabel(alert.symbol));
  const rule=rulesById.get(alert.rule_id);
  if(rule) add("Condition",describeRule(rule.condition));
  add("Triggered",alert.triggered_at);add("Detected",alert.detected_at);
  const latency=Date.parse(alert.detected_at)-Date.parse(alert.triggered_at);
  add(alert.symbol.startsWith("EVAL:") ? "Replay timestamp → detection" : alert.news ? "Publication → detection" : "Arrival → detection",number.format(latency)+" ms");
  add("Alert ID",alert.alert_id);add("Rule ID",alert.rule_id);
  for(const [key,value] of Object.entries(alert.values ?? {})) {
    let label=key;
    try {label=operandText({indicator:JSON.parse(key)});} catch { /* Price and field keys are already readable. */ }
    add(label,number.format(value));
  }
  body.replaceChildren(fields);
  if(alert.news) body.append(element("p",alert.news.title));
  body.append(element("p",alert.symbol.startsWith("EVAL:") ? "Practice receipts preserve the submitted event time. This replay gap is not a live-feed latency measurement." : alert.news ? "News receipts use the publication time supplied by the provider." : "For live prices, timing starts when the WebSocket event arrives. The provider’s candle timestamp is used separately for indicator calculation.","latency-note"));
  $("receipt").showModal();
}

async function refresh() {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 8000);
  const options = {signal: controller.signal};
  const feedUpdate = refreshFeed(options).catch(() => {
    $("feed-status").textContent = "Connection interrupted";
    $("feed-status").dataset.online = "false";
  });
  const updates = [refreshInbox(options), refreshQuotes(options), feedUpdate];
  if (visibleRuleRevision !== rulesRevision) updates.push(refreshRuleList(options));
  await Promise.allSettled(updates);
  clearTimeout(timeout);
  setTimeout(refresh, 2000);
}
refresh();

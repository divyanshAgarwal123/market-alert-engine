import {setupBuilder} from "/builder.js";
import {setupCrossing} from "/crossing.js";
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
  if ("field" in operand) return operand.field;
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

const readRule = setupBuilder();
setupCrossing(runPractice);
const editor = $("editor");
function openEditor() {
  message($("form-status"),"");
  editor.showModal();
  $("name").focus();
}
$("new-rule").addEventListener("click",openEditor);
$("manage-create").addEventListener("click",openEditor);
$("cancel-rule").addEventListener("click",()=>editor.close());
$("close-history").addEventListener("click",()=>$("replay-panel").close());

async function createRule(rule) {
  return await request(root+"/rules",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(rule)});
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
    const selected = readRule();
    const symbols = $("symbols").value.split(",").map(value => value.trim()).filter(Boolean);
    await createRule({name:$("name").value,symbols,condition:selected});
    message($("workspace-status"), "Activated "+$("name").value+".");
    $("name").value = "";
    editor.close();
    await refreshRules();
  } catch (error) {
    message(editor.open ? status : $("workspace-status"), error.message, true);
  } finally { submit.disabled=false; }
});

let rulesById = new Map();
async function refreshRules() {
  const {rules} = await request(root + "/rules");
  rulesById = new Map(rules.map(rule => [rule.rule_id, rule]));
  $("rule-count").textContent = number.format(rules.length);
  $("rules").replaceChildren(...rules.map(ruleRow));
  if (!rules.length) $("rules").append(emptyState("No rules yet","Create a rule for a market symbol, or try the sample in your inbox."));
}

function supportsDaily(condition) {
  const children = condition.all ?? condition.any;
  if (children) return children.every(supportsDaily);
  return !condition.news && [condition.left,condition.right].every(op => !op?.indicator || op.indicator.interval === "1day");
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
    try { await request(root + "/rules/" + rule.rule_id, {method:"DELETE"}); await refreshRules(); }
    catch (error) { message($("workspace-status"),error.message,true); }
  });
  if (supportsDaily(rule.condition) && rule.symbols.every(symbol => !symbol.startsWith("EVAL:"))) actions.append(backtest);
  actions.append(remove);
  row.append(info,actions);
  return row;
}

async function runBacktest(rule) {
  $("backtest-title").textContent=rule.name;
  if (!$("replay-panel").open) $("replay-panel").showModal();
  const pane = $("backtest");
  message(pane,"Loading closed daily candles…");
  try {
    const {alerts} = await request(root + "/rules/" + rule.rule_id + "/backtest?days=30");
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
  } catch (error) { message(pane,error.message,true); }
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
    g.fillStyle="#405fd5";g.fillRect(x-1,y-1,2,2);
  }
  g.strokeStyle="#405fd5";g.lineWidth=2;g.stroke();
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
async function refreshInbox() {
  const recent = new Date(Date.now()-7*24*3600*1000).toISOString();
  const [{alerts},status] = await Promise.all([request(root+"/alerts?since="+encodeURIComponent(recent)),request("/status")]);
  $("feed-status").textContent = status.feed?.connected ? "Feed connected" : status.feed?.configured ? "Awaiting feed" : "Feed offline";
  $("feed-status").dataset.online=String(Boolean(status.feed?.connected));
  $("feed-count").textContent=number.format(status.ticks_processed);
  updateFlow(status);
  $("alert-count").textContent=number.format(alerts.length);
  const signature = alerts.map(alert => alert.alert_id).join(",");
  if (signature === lastSignature) return;
  lastSignature = signature;
  const inbox = $("inbox");
  inbox.replaceChildren(...alerts.toReversed().slice(0,50).map(alert => {
    const row = element("li",undefined,"list-item");
    const data = element("div");
    const seenPrice = alert.values?.price;
    const description = (rulesById.get(alert.rule_id)?.name ?? alert.symbol) + (seenPrice === undefined ? "" : " · " + number.format(seenPrice));
    data.append(element("strong",alert.news?.title ?? description),element("p",symbolLabel(alert.symbol) + " · " + new Date(alert.triggered_at).toLocaleString(),"detail numeric"));
    row.append(data);
    return row;
  }));
  if (!alerts.length) inbox.append(emptyState("No alerts in the last 7 days","An alert appears here when a rule fires. Test the replay to see one."));
}

async function refresh() {
  try { await refreshInbox(); }
  catch { $("feed-status").textContent = "Connection interrupted"; $("feed-status").dataset.online="false"; }
  setTimeout(refresh, 2000);
}
refreshRules().catch(error => { message($("workspace-status"),error.message,true); $("rules").replaceChildren(emptyState("Couldn’t load rules","Reload the workspace to try again.")); }).finally(refresh);

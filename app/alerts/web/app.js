const $ = id => document.getElementById(id);
let trader = localStorage.getItem("market-alerts-trader");
if (!trader) {
  trader = "trader-" + crypto.randomUUID();
  localStorage.setItem("market-alerts-trader", trader);
}
const root = "/users/" + encodeURIComponent(trader);
const condition = (metric, operator, threshold) => ({left: metric, op: operator, right: {value: threshold}});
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
  return indicator.name.toUpperCase() + "(" + (indicator.time_period ?? "default") + ", " + indicator.interval + ")";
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

$("metric").addEventListener("change", () => { const metric = $("metric").value; $("indicator-settings").hidden = metric === "price" || metric === "news"; $("comparison").hidden = metric === "news"; });
$("example").addEventListener("click", () => {
  $("condition").value = JSON.stringify({all: [
    condition({price:{}}, "crosses_above", 95000),
    condition({indicator:{name:"rsi",interval:"5min",time_period:14}}, "lt", 60)
  ]}, null, 2);
});

$("rule-form").addEventListener("submit", async event => {
  event.preventDefault();
  const status = $("form-status");
  try {
    let selected;
    if ($("advanced").open && $("condition").value.trim()) {
      selected = JSON.parse($("condition").value);
    } else {
      const metric = $("metric").value;
      if ($("value").value === "") throw new Error("Enter a threshold.");
      const operand = metric === "price" ? {price:{}} : {indicator:{name:metric,interval:$("interval").value,time_period:Number($("period").value)}};
      selected = metric === "news" ? {news:{}} : condition(operand, $("operator").value, Number($("value").value));
    }
    const symbols = $("symbols").value.split(",").map(value => value.trim()).filter(Boolean);
    await request(root + "/rules", {
      method:"POST", headers:{"Content-Type":"application/json"},
      body:JSON.stringify({name:$("name").value,symbols,condition:selected})
    });
    message(status, "Rule created.");
    $("name").value = "";
    await refreshRules();
  } catch (error) {
    message(status, error.message, true);
  }
});

let rulesById = new Map();
async function refreshRules() {
  const {rules} = await request(root + "/rules");
  rulesById = new Map(rules.map(rule => [rule.rule_id, rule]));
  $("rule-count").textContent = rules.length + " watching";
  $("rules").replaceChildren(...rules.map(ruleRow));
  if (!rules.length) $("rules").append(element("li","Create a rule to start watching a symbol.","empty"));
}

function ruleRow(rule) {
  const row = element("li", undefined, "list-item");
  const info = element("div");
  info.append(element("strong",rule.name), element("p",rule.symbols.join(", ") + " · " + describeRule(rule.condition),"detail"));
  const actions = element("div",undefined,"actions");
  const backtest = element("button","Backtest");
  backtest.addEventListener("click", () => runBacktest(rule));
  const remove = element("button","Delete");
  remove.setAttribute("aria-label","Delete " + rule.name);
  remove.addEventListener("click", async () => {
    try { await request(root + "/rules/" + rule.rule_id, {method:"DELETE"}); await refreshRules(); }
    catch (error) { message($("form-status"),error.message,true); }
  });
  if (!rule.condition.news) actions.append(backtest);
  actions.append(remove);
  row.append(info,actions);
  return row;
}

async function runBacktest(rule) {
  $("replay-panel").hidden = false;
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

let lastSignature = "";
async function refreshInbox() {
  const recent = new Date(Date.now()-7*24*3600*1000).toISOString();
  const [{alerts},status] = await Promise.all([request(root+"/alerts?since="+encodeURIComponent(recent)),request("/status")]);
  $("feed-status").textContent = status.feed?.connected ? "Live market feed connected" : status.feed?.configured ? "Feed waiting for a live subscription" : "Live feed awaiting configuration";
  $("feed-count").textContent = number.format(status.ticks_processed) + " ticks checked";
  const signature = alerts.map(alert => alert.alert_id).join(",");
  if (signature === lastSignature) return;
  lastSignature = signature;
  const inbox = $("inbox");
  inbox.replaceChildren(...alerts.toReversed().slice(0,50).map(alert => {
    const row = element("li",undefined,"list-item");
    const data = element("div");
    const seenPrice = alert.values?.price;
    const description = (rulesById.get(alert.rule_id)?.name ?? alert.symbol) + (seenPrice === undefined ? "" : " · " + number.format(seenPrice));
    data.append(element("strong",alert.news?.title ?? description),element("p",alert.symbol + " · " + new Date(alert.triggered_at).toLocaleString(),"detail numeric"));
    row.append(data);
    return row;
  }));
  if (!alerts.length) inbox.append(element("li","Alerts will appear when an active rule first becomes true.","empty"));
}

async function refresh() {
  try { await refreshInbox(); }
  catch { $("feed-status").textContent = "Unable to load live status"; }
  setTimeout(refresh, 2000);
}
refreshRules().catch(error => message($("form-status"),error.message,true)).finally(refresh);

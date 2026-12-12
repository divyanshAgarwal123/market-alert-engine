const byId = id => document.getElementById(id);
const metrics = {price: "Price", rsi: "RSI", sma: "SMA", ema: "EMA", roc: "Rate of change", macd: "MACD", bbands: "Bollinger Bands"};
const operators = {crosses_above: "Crosses above", crosses_below: "Crosses below", gt: "Above", lt: "Below", gte: "At or above", lte: "At or below"};

function select(options, value) {
  const control = document.createElement("select");
  for (const [key, text] of Object.entries(options)) control.add(new Option(text, key));
  control.value = value;
  return control;
}
function field(title, control) {
  const label = document.createElement("label");
  control.setAttribute("aria-label",title);
  label.append(title, control);
  return label;
}
function button(label, action) {
  const b = document.createElement("button");
  b.type = "button";
  b.textContent = label;
  b.addEventListener("click", action);
  return b;
}
function numberInput(value, integer = false) {
  const el = document.createElement("input");
  el.type = "number";
  el.step = integer ? "1" : "any";
  if (integer) { el.min = "1"; el.max = "1000"; }
  el.required = true;
  el.value = value;
  return el;
}
function comparison(metricName = "price", operator = "crosses_above", value = 95000, spec = {}) {
  const node = document.createElement("div");
  node.className = "clause";
  const metric = select(metrics, metricName);
  const op = select(operators, operator);
  const threshold = numberInput(value);
  const interval = select({"1min":"1 minute","5min":"5 minutes","1h":"1 hour","1day":"Daily"}, "5min");
  const period = numberInput(14, true);
  const study = document.createElement("fieldset");
  study.className = "pair panel";
  const periodLabel=field("Period", period);
  const line = document.createElement("select");
  const lineLabel=field("Indicator line",line);
  const lines = {
    macd:{macd:"MACD",macd_signal:"Signal line",macd_hist:"Histogram"},
    bbands:{upper_band:"Upper band",middle_band:"Middle band",lower_band:"Lower band"}
  };
  study.append(field("Interval", interval), periodLabel, lineLabel);
  function toggleStudy() {
    study.hidden = study.disabled = metric.value === "price";
    periodLabel.hidden = period.disabled = metric.value === "macd";
    lineLabel.hidden = line.disabled = !lines[metric.value];
    line.replaceChildren(...Object.entries(lines[metric.value] ?? {}).map(([v,text])=>new Option(text,v)));
    period.value = metric.value === "bbands" ? 20 : metric.value === "rsi" ? 14 : 9;
  }
  metric.addEventListener("change", toggleStudy);
  toggleStudy();
  if(spec.interval) interval.value=spec.interval;
  if(spec.time_period) period.value=spec.time_period;
  if(spec.output ?? spec.component) line.value=spec.output ?? spec.component;
  const pair = document.createElement("div");
  pair.className = "pair";
  pair.append(field("Comparison", op), field("Threshold", threshold));
  node.append(field("Metric", metric), study, pair);
  return {node, read() {
    const indicator={name:metric.value,interval:interval.value};
    if (!period.disabled) indicator.time_period=period.valueAsNumber;
    if (!line.disabled) indicator.output=line.value;
    const left = metric.value === "price" ? {price:{}} : {indicator};
    return {left, op:op.value, right:{value:threshold.valueAsNumber}};
  }};
}

function group(initial = [comparison()], join = "all") {
  const node = document.createElement("div");
  node.className = "group";
  const match = select({all:"All conditions (AND)", any:"Any condition (OR)"}, join);
  const list = document.createElement("div");
  const children = [];
  const removeButtons = [];
  function add(child) {
    const entry = document.createElement("div");
    entry.className = "branch";
    const remove = button("Remove", () => {
      const i = children.indexOf(child);
      children.splice(i,1);
      removeButtons.splice(i,1);
      entry.remove();
      removeButtons.forEach(b => { b.disabled = children.length === 1; });
      match.focus();
    });
    remove.setAttribute("aria-label",child.node.className === "group" ? "Remove group" : "Remove condition");
    remove.className = "remove";
    children.push(child);
    removeButtons.push(remove);
    removeButtons.forEach(b => { b.disabled = children.length === 1; });
    entry.append(child.node,remove);
    list.append(entry);
  }
  initial.forEach(add);
  const actions = document.createElement("div");
  actions.className = "group-actions";
  actions.append(button("+ Condition", () => add(comparison())),button("+ Group", () => add(group())));
  node.append(field("Match",match),list,actions);
  return {node, read() {
    const conditions = children.map(child => child.read());
    return conditions.length === 1 ? conditions[0] : {[match.value]:conditions};
  }};
}

function visualCondition(condition) {
  const children=condition.all ?? condition.any;
  if(children) {
    const nodes=children.map(visualCondition);
    return nodes.every(Boolean) ? group(nodes,condition.any ? "any" : "all") : null;
  }
  if(!condition.left || !condition.right || !("value" in condition.right)) return null;
  const indicator=condition.left.indicator;
  if(indicator && Object.keys(indicator).some(k=>!["name","interval","time_period","output","component"].includes(k))) return null;
  if(!condition.left.price && !indicator) return null;
  if(indicator && (!metrics[indicator.name] || !["1min","5min","1h","1day"].includes(indicator.interval))) return null;
  return comparison(indicator?.name ?? "price",condition.op,condition.right.value,indicator ?? {});
}

export function setupBuilder() {
  const mode = byId("mode");
  const json = byId("condition");
  let root = group();
  byId("builder").replaceChildren(root.node);
  let previousVisual = "";
  let jsonEdited = false;
  json.addEventListener("input", () => { jsonEdited = true; });
  mode.addEventListener("change", () => {
    byId("visual-panel").hidden = byId("visual-panel").disabled = mode.value !== "visual";
    byId("json-panel").hidden = byId("json-panel").disabled = mode.value !== "json";
    byId("news-help").hidden = mode.value !== "news";
    if (mode.value === "json" && !jsonEdited) {
      previousVisual = JSON.stringify(root.read(), null, 2);
      json.value = previousVisual;
    }
    if (json.value === previousVisual) jsonEdited = false;
  });
  byId("example").addEventListener("click", () => {
    root = group([comparison(),comparison("rsi","lt",40)]);
    byId("builder").replaceChildren(root.node);
    byId("symbols").value = "BTC/USD";
    byId("name").value = "BTC breakout with low RSI";
  });
  return {
    read: () => mode.value === "json" ? JSON.parse(json.value) : mode.value === "news" ? {news:{}} : root.read(),
    load(rule, preserveDefinition=false) {
      const visual=preserveDefinition ? null : visualCondition(rule.condition);
      if(visual) {
        root=visual.node.className==="group" ? visual : group([visual]);
        byId("builder").replaceChildren(root.node);
      }
      mode.value=rule.condition.news ? "news" : visual ? "visual" : "json";
      jsonEdited=mode.value === "json";
      json.value=JSON.stringify(rule.condition,null,2);
      mode.dispatchEvent(new Event("change"));
      byId("name").value=rule.name;
      byId("symbols").value=rule.symbols.join(", ");
    }
  };
}

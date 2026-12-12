#!/usr/bin/env python3
"""Replay real closed BTC/USD candles through an owned local engine and compare its indicators."""
import argparse
import datetime as dt
import json
import os
import secrets
import urllib.parse
import urllib.request


def request(url, *, data=None, key=None, token=None):
    headers = {"Content-Type": "application/json"}
    if key:
        headers["Authorization"] = "apikey " + key
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(url, data=None if data is None else json.dumps(data).encode(), headers=headers)
    with urllib.request.urlopen(req, timeout=30) as response:
        return json.load(response)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:8080")
    args = parser.parse_args()
    engine = args.url.rstrip("/")
    vendor = os.environ["TWELVE_DATA_API_KEY"]
    token = os.environ["EVAL_TOKEN"]
    run = secrets.token_hex(6)
    user = engine + "/users/indicator-check-" + run
    results = []
    for interval, minutes in [("1min", 1), ("5min", 5), ("1h", 60)]:
        def provider(endpoint, params=None):
            now = dt.datetime.now(dt.timezone.utc)
            start = now.replace(second=0, microsecond=0) - dt.timedelta(minutes=now.minute % minutes)
            query = {"symbol": "BTC/USD", "interval": interval, "timezone": "UTC", "outputsize": 350,
                     "end_date": (start - dt.timedelta(seconds=1)).strftime("%Y-%m-%d %H:%M:%S")}
            query.update(params or {})
            body = request("https://api.twelvedata.com/" + endpoint + "?" + urllib.parse.urlencode(query), key=vendor)
            if "values" not in body:
                raise ValueError(f"{endpoint} returned provider code {body.get('code')}")
            return {row["datetime"]: row for row in body["values"]}

        candles = provider("time_series")
        specs = []
        shared = set(candles)
        for name in ["sma", "ema", "rsi", "macd", "bbands", "roc"]:
            params = {} if name == "macd" else {"time_period": 14}
            series = provider(name, params)
            shared.intersection_update(series)
            fields = {"macd": ["macd", "macd_signal", "macd_hist"], "bbands": ["upper_band", "middle_band", "lower_band"]}.get(name, [name])
            for field in fields:
                specs.append(({"name": name, "interval": interval, **params, "component": field}, series))
        last = max(shared)
        rows = [candles[t] for t in sorted(candles) if t <= last]
        prices = [float(r["close"]) for r in rows]
        sentinel = max(prices) + 100
        symbol = "EVAL:PARITY:" + run.upper() + ":" + interval.upper()
        expected = {}
        for spec, series in specs:
            field = spec["component"]
            condition = {"all": [
                {"left": {"price": {}}, "op": "gte", "right": {"value": sentinel}},
                {"left": {"indicator": spec}, "op": "gt", "right": {"value": -1e30}},
            ]}
            rule = request(user + "/rules", data={"name": field, "symbols": [symbol], "condition": condition})
            expected[rule["rule_id"]] = (field, float(series[last][field]))
        def parse_date(row):
            return dt.datetime.strptime(row["datetime"], "%Y-%m-%d %H:%M:%S").replace(tzinfo=dt.timezone.utc)
        events = [{"symbol": symbol, "price": price, "timestamp": parse_date(row).isoformat()} for row, price in zip(rows, prices)]
        finish = parse_date(rows[-1]) + dt.timedelta(minutes=minutes)
        events.append({"symbol": symbol, "price": sentinel, "timestamp": finish.isoformat()})
        request(engine + "/eval/ticks", token=token, data={"ticks": events})
        observed = {a["rule_id"]: a for a in request(user + "/alerts")["alerts"]}
        for rid, (field, reference) in expected.items():
            values = observed.get(rid, {}).get("values", {})
            actual = next((v for k, v in values.items() if k != "price"), None)
            pct = None if actual is None else 100 * abs(actual - reference) / max(1e-12, abs(reference))
            results.append({"interval": interval, "field": field, "closed_bar_utc": last, "bars": len(rows),
                            "reference": reference, "computed": actual, "error_percent": pct})
    print(json.dumps(results, indent=2))
    return int(any(row["error_percent"] is None or row["error_percent"] > 0.5 for row in results))


if __name__ == "__main__":
    raise SystemExit(main())

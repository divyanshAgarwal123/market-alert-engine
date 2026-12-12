#!/usr/bin/env python3
"""Smoke-test a deployed hackathon engine in a fresh trader namespace."""
import argparse
import datetime as dt
import json
import secrets
import urllib.error
import urllib.request

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", required=True)
    base = parser.parse_args().url.rstrip("/")
    suffix = secrets.token_hex(6)
    root = "/users/audit-" + suffix
    symbol = "EVAL:AUDIT:" + suffix.upper()
    created = []

    def call(path, method="GET", data=None, expected=200):
        req = urllib.request.Request(base + path, method=method)
        if data is not None:
            req.add_header("Content-Type", "application/json")
            req.data = json.dumps(data).encode()
        try:
            response = urllib.request.urlopen(req, timeout=40)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            assert response.status == expected, (method, path, response.status, expected)
            body = response.read()
            if response.headers.get_content_type() == "application/json":
                result = json.loads(body)
                if expected >= 400:
                    assert isinstance(result.get("error"), str) and result["error"], path
                return result
            return body

    def create(name, symbols, condition):
        rid = call(root + "/rules", "POST", {"name": name, "symbols": symbols, "condition": condition}, 201)["rule_id"]
        created.append(rid)
        return rid

    price = {"left": {"price": {}}, "op": "crosses_above", "right": {"value": 100}}
    try:
        for path, marker in [("/", b"Alert workspace"), ("/styles.css", b"@font-face"),
                             ("/app.js", b"refreshRules"), ("/crossing.js", b"setupCrossing"),
                             ("/builder.js", b"setupBuilder"), ("/market.js", b"setupMarket"), ("/inspector.js", b"setupInspector"), ("/inspector.css",b".inspect"), ("/dm-sans.woff2", b"wOF2"),
                             ("/FONT-LICENSE.txt", b"SIL OPEN FONT LICENSE")]:
            assert marker in call(path), path
        spec = call("/openapi.json")
        operations = {op["operationId"] for resource in spec["paths"].values()
                      for method, op in resource.items() if method in ("get","post","delete")}
        assert len(operations) == 14
        assert call("/healthz")["status"] == "ok"
        status = call("/status")
        assert isinstance(status["ticks_processed"], int) and "connected" in status["feed"]
        assert [s["tick"] for s in call("/demo/crossing")["steps"] if s.get("alert_id")] == [2,5]
        assert not any(s.get("alert_id") for s in call("/demo/crossing?threshold=104")["steps"])
        call("/demo/crossing?threshold=no", expected=400)
        print("PASS dashboard, assets, OpenAPI, health, status and sample replay")
        demo = call("/demo/inspection?path=1.2&threshold=70")["events"]
        assert sum(e["result"]=="fired" for e in demo)==1 and sum(e.get("alternative")=="fired" for e in demo)==2
        assert demo[-1]["revisions"][0]["revised"]=="fired"
        call("/demo/inspection?path=8&threshold=20", expected=400)
        rid = create("Audit crossing", [symbol], price)
        call(root+"/inspection","POST",{"rule_id":rid,"symbol":symbol},204)
        call(root+"-other/inspection",expected=404)

        assert [r["rule_id"] for r in call(root + "/rules")["rules"]] == [rid]
        assert call(root + "-other/rules")["rules"] == []
        assert call(root + "/quotes")["quotes"] == []
        assert call(root + "-other/quotes")["quotes"] == []
        call(root + "/rules", "POST", {"name":"Incomplete"}, 400)
        for interval in ("1min","1day"):
            invalid = {"left":{"indicator":{"name":"macd","interval":interval,"output":"wrong_line"}},
                       "op":"gt","right":{"value":0}}
            error = call(root + "/rules", "POST", {"name":"Invalid output","symbols":[symbol],"condition":invalid}, 400)
            assert "output" in error["error"]
        intraday = {"left":{"indicator":{"name":"sma","interval":"5min"}}, "op":"gt", "right":{"value":5}}
        for source in ({"field":"statistics.valuations_metrics.trailing_pe"},{"indicator":{"name":"sma","interval":"1day"}}):
            mixed = {"all":[intraday,{"any":[{"left":source,"op":"gt","right":{"value":0}}]}]}
            error = call(root + "/rules","POST",{"name":"Mixed intervals","symbols":[symbol],"condition":mixed},400)
            assert "separate rules" in error["error"]
        print("PASS rule creation, listing, user isolation and validation")
        start = dt.datetime.now(dt.timezone.utc) - dt.timedelta(seconds=6)
        def tick(i, value, instrument=symbol):
            return {"symbol":instrument, "timestamp":(start + dt.timedelta(seconds=i)).isoformat(), "price":value}
        prices = [99,101,102,98,104]
        result = call("/eval/ticks","POST",{"ticks":[tick(i,p) for i,p in enumerate(prices)]})
        assert result == {"accepted": 5}
        call("/eval/ticks","POST",{"ticks":[tick(6,90),tick(0,105)]},400)
        call("/eval/ticks","POST",{"ticks":[tick(5,101,"BTC/USD")]},400)
        assert call("/eval/ticks","POST",{"ticks":[tick(5,103)]}) == {"accepted":1}
        alerts = call(root + "/alerts")["alerts"]
        assert len(alerts) == 2 and len({a["alert_id"] for a in alerts}) == 2
        assert [a["values"]["price"] for a in alerts] == [101,104]
        for a, i in zip(alerts,(1,4)):
            assert dt.datetime.fromisoformat(a["triggered_at"].replace("Z","+00:00")) == start + dt.timedelta(seconds=i)
        events = call(root+"/inspection")["events"]
        assert [e["alert_id"] for e in events if e.get("alert_id")] == [a["alert_id"] for a in alerts]
        call(root+"/inspection","DELETE",expected=204)
        call(root+"/inspection",expected=404)
        cutoff = alerts[-1]["detected_at"]
        assert call(root + "/alerts?since=" + cutoff)["alerts"] == [a for a in alerts if a["detected_at"] >= cutoff]
        assert call(root + "-other/alerts")["alerts"] == []
        call(root + "/alerts?since=yesterday",expected=400)
        print("PASS public ordered tick batches, atomic rejection, alert identity, trigger times and inclusive since filter")
        daily = create("Daily comparison", ["AAPL","MSFT"], price)
        quotes = call(root + "/quotes")["quotes"]
        assert [q["symbol"] for q in quotes] == ["AAPL","MSFT"]
        assert all(set(q) == {"symbol","price","received_at","source_time"} for q in quotes)
        backtest = root + "/rules/" + daily + "/backtest"
        assert isinstance(call(backtest+"?days=30")["alerts"],list)
        call(backtest + "?days=0",expected=400)
        call(root + "/rules/" + rid + "/backtest",expected=400)
        call(root + "/rules/absent/backtest",expected=404)
        print("PASS daily backtest, unsupported history and missing rule")
    finally:
        for rid in created:
            path = root + "/rules/" + rid
            call(path, "DELETE", expected=204)
            call(path, "DELETE", expected=404)
    assert call(root+"/rules")["rules"] == []
    print("PASS rule deletion and cleanup")

if __name__ == "__main__":
    main()

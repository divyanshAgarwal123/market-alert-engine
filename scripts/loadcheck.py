#!/usr/bin/env python3
"""End-to-end burst check on an engine you control. Uses a fresh eval namespace."""

import argparse
import concurrent.futures
import datetime as dt
import json
import math
import queue
import random
import secrets
import threading
import time
import urllib.parse
import urllib.request
from collections import Counter, defaultdict


def iso(timestamp):
    return dt.datetime.fromtimestamp(timestamp, dt.timezone.utc).isoformat(timespec="microseconds").replace("+00:00", "Z")


def parse(timestamp):
    # Go preserves nanoseconds. Python datetime stores microseconds.
    base, dot, digits = timestamp.rstrip("Z").partition(".")
    fraction = "." + digits[:6].ljust(6, "0") if dot else ""
    return dt.datetime.fromisoformat(base + fraction + "+00:00")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--url", default="http://127.0.0.1:8080")
    parser.add_argument("--users", type=int, default=200)
    parser.add_argument("--rules", type=int, default=20, help="Rules per user")
    parser.add_argument("--symbols", type=int, default=100)
    parser.add_argument("--rate", type=int, default=1000)
    parser.add_argument("--seconds", type=int, default=20)
    parser.add_argument("--burst-rate", type=int, default=5000)
    parser.add_argument("--burst-seconds", type=int, default=10)
    parser.add_argument("--batch", type=int, default=100)
    parser.add_argument("--distinct", action="store_true", help="Give every rule a different threshold")
    parser.add_argument("--inspect-burst", action="store_true", help="Capture the hot symbol for a real rule as burst traffic starts")
    args = parser.parse_args()
    if min(args.users, args.rules, args.symbols, args.rate, args.seconds, args.burst_rate, args.burst_seconds, args.batch) < 1:
        parser.error("workload values must be positive")
    base = args.url.rstrip("/")
    run = "load-" + secrets.token_hex(4)
    names = [run + "-" + str(i) for i in range(args.users)]
    symbols = ["EVAL:" + run.upper() + ":" + str(i) for i in range(args.symbols)]

    def request(method, path, body=None):
        headers = {"Content-Type": "application/json"} if body is not None else {}
        data = json.dumps(body, separators=(",", ":")).encode() if body is not None else None
        query = urllib.request.Request(base + path, data=data, headers=headers, method=method)
        with urllib.request.urlopen(query, timeout=60) as response:
            return None if response.status == 204 else json.load(response)

    def create_user(config):
        j, user = config
        created = []
        for k in range(args.rules):
            # Half of each watchlist targets the hot instrument. Only selected rules fire.
            symbol_no = 0 if k % 2 == 0 else (j + k) % len(symbols)
            eligible = (j + k) % 13 == 0
            threshold = 100 if eligible else 1000
            if args.distinct:
                threshold += (j * args.rules + k) / (args.users * args.rules)
            response = request("POST", "/users/" + user + "/rules", {
                "name": f"Cross {threshold}",
                "symbols": [symbols[symbol_no]],
                "condition": {"left": {"price": {}}, "op": "crosses_above", "right": {"value": threshold}},
            })
            if eligible:
                created.append((symbol_no, response["rule_id"]))
        return created

    rule_ids = defaultdict(list)
    with concurrent.futures.ThreadPoolExecutor(max_workers=20) as pool:
        for group in pool.map(create_user, enumerate(names)):
            for symbol_no, rule_id in group:
                rule_ids[symbol_no].append(rule_id)

    rng = random.Random(20261212)
    schedule = []
    previous = {}
    expected = Counter()
    offset = 0
    wall_start = time.time() + 1.5
    planned_start = time.monotonic() + 1.5
    for rate, seconds, hot in [(args.rate, args.seconds, False), (args.burst_rate, args.burst_seconds, True)]:
        for i in range(rate * seconds):
            symbol_no = 0 if hot and rng.random() < 0.8 else rng.randrange(args.symbols)
            value = 110 if rng.randrange(500) == 0 else 90
            delta = offset + i / rate
            timestamp = iso(wall_start + delta)
            event = {"symbol": symbols[symbol_no], "price": value, "timestamp": timestamp}
            if value == 110 and previous.get(symbol_no) == 90:
                for rule_id in rule_ids[symbol_no]:
                    expected[(rule_id, event["symbol"], parse(timestamp))] += 1
            previous[symbol_no] = value
            schedule.append((planned_start + delta, event))
        offset += seconds

    outgoing = queue.Queue()
    acknowledged = 0
    max_depth = 0
    max_sender_lag = 0.0
    failure = []
    ack_latency = []

    capture_started = False

    def send():
        nonlocal acknowledged, capture_started
        while True:
            item = outgoing.get()
            if item is None:
                return
            planned, ticks = item
            try:
                if args.inspect_burst and not capture_started and planned >= planned_start + args.seconds:
                    request("POST", "/users/"+names[0]+"/inspection", {"rule_id":rule_ids[0][0],"symbol":symbols[0]})
                    capture_started = True
                reply = request("POST", "/eval/ticks", {"ticks": ticks})
                if reply["accepted"] != len(ticks):
                    raise ValueError(f"expected to commit {len(ticks)} ticks, got {reply['accepted']}")
                acknowledged += reply["accepted"]
                ack_latency.append(time.monotonic() - planned)
            except Exception as error:
                failure.append(str(error))
                return

    sender = threading.Thread(target=send, daemon=True)
    sender.start()
    for start in range(0, len(schedule), args.batch):
        batch = schedule[start:start + args.batch]
        deadline = batch[-1][0]
        time.sleep(max(0, deadline - time.monotonic()))
        max_sender_lag = max(max_sender_lag, time.monotonic() - deadline)
        outgoing.put((deadline, [item[1] for item in batch]))
        max_depth = max(max_depth, outgoing.qsize())
        if failure:
            break
    outgoing.put(None)
    sender.join()
    if failure:
        raise SystemExit(failure[0])
    elapsed = time.monotonic() - planned_start

    def retrieve(user):
        since = urllib.parse.quote(iso(wall_start - 1))
        return request("GET", "/users/" + user + "/alerts?since=" + since)["alerts"]

    delivered = Counter()
    ids = set()
    duplicate_ids = 0
    latency = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=20) as pool:
        for result in pool.map(retrieve, names):
            for alert in result:
                event_time = parse(alert["triggered_at"])
                delivered[(alert["rule_id"], alert["symbol"], event_time)] += 1
                duplicate_ids += alert["alert_id"] in ids
                ids.add(alert["alert_id"])
                latency.append((parse(alert["detected_at"]) - event_time).total_seconds())

    def p95_ms(samples):
        ordered = sorted(samples)
        return round(1000 * ordered[math.ceil(len(ordered) * .95) - 1], 2) if ordered else None

    missing = sum((expected - delivered).values())
    duplicate = sum(max(0, n - expected[key]) for key, n in delivered.items() if key in expected)
    unexpected = sum(n for key, n in delivered.items() if key not in expected)
    result = {
        "users": args.users,
        "distinct_thresholds": args.distinct,
        "rules": args.users * args.rules,
        "symbols": args.symbols,
        "steady_ticks_per_sec": args.rate,
        "burst_ticks_per_sec": args.burst_rate,
        "burst_hot_fraction": .8,
        "ticks_offered": len(schedule),
        "ticks_committed": acknowledged,
        "average_committed_ticks_per_sec": round(acknowledged / elapsed),
        "expected_alerts": sum(expected.values()),
        "delivered_alerts": sum(delivered.values()),
        "missed": missing,
        "duplicate": duplicate,
        "duplicate_ids": duplicate_ids,
        "false_alerts": unexpected,
        "detection_p95_ms": p95_ms(latency),
        "detection_max_ms": round(1000 * max(latency), 2) if latency else None,
        "batch_ack_p95_ms_after_offer": p95_ms(ack_latency),
        "max_buffered_batches": max_depth,
        "generator_max_lateness_ms": round(max_sender_lag * 1000, 2),
        "drain_ms": round(1000 * max(0, elapsed - offset), 2),
    }
    if args.inspect_burst:
        trace = request("GET", "/users/"+names[0]+"/inspection")["events"]
        assert len(trace)==64 and all(e.get("alert_id") in ids for e in trace if e["result"]=="fired")
        result["captured_hot_symbol_events"] = len(trace)
    print(json.dumps(result, indent=2))
    return int(bool(acknowledged != len(schedule) or missing or duplicate or duplicate_ids or unexpected or not latency or max(latency) >= 1))


if __name__ == "__main__":
    raise SystemExit(main())

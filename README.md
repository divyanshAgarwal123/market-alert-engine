# Relay · Market Alert Engine

A Go service that watches a trader’s rules against Twelve Data quotes. Each false-to-true transition produces one durable alert per rule and symbol. The dashboard shows the triggering price and time, active rules and a 30-trading-day comparison across watched symbols.

[Open Relay and the public API](https://senate-search-financing-secrets.trycloudflare.com/) · [Alternate API base](https://f1a6-2405-201-4018-c8ad-e499-e01b-d923-255.ngrok-free.app/) · [Machine-readable API](app/alerts/web/openapi.json) · [Official backend challenge](https://github.com/twelvedata/hackathon-backend)

Both HTTPS endpoints serve the same Go process and persistent Docker volume. The tunnel agents relaunch at login and on failure. Availability requires this Mac, its network and Docker to stay online. A new quick tunnel can change the dashboard address. A fresh browser gets its own trader namespace. The challenge API uses user IDs in paths and does not authenticate trader accounts. Use demo data.

## Run

Use Go 1.26.2+ or Docker. Set the provider key in the TWELVE_DATA_API_KEY environment variable. Judges can post ordered EVAL-prefixed ticks directly to the public evaluation endpoint. The dashboard and OpenAPI are served at the root and `/openapi.json`.

```sh
go test -race ./...
go run ./cmd/marketalerts
```

The native defaults are `127.0.0.1:8080` and `var/alerts.db`. Docker publishes port 8080 and persists the database under `/data`. Export the provider key in the shell before running the container.

```sh
docker build -t market-alert-engine .
docker run -d --name market-alerts --restart unless-stopped \
  -e TWELVE_DATA_API_KEY \
  -v market-alerts-data:/data -p 127.0.0.1:8080:8080 market-alert-engine
curl -fsS http://127.0.0.1:8080/healthz
```

Run one writer per database file. Place a TLS reverse proxy in front of port 8080 for remote access. `/status` exposes received tick and alert counts, REST requests, throttling, the age of the provider’s candle timestamp when its latest quote arrived and the latest database batch commit duration. Process counters reset on restart. Rules, alert history and evaluation state persist.

## Try the dashboard

The workspace opens on the **Rule inspector**. Event 4 of the practice feed crosses from 99 to 101. The one-minute RSI is 66.667, above the rule’s cutoff of 40, so the rule stays silent. Choose **Compare** with a proposed cutoff of 70. The preview adds event 4 and keeps the original firing at event 7. Select **Candle corrected** to see the later revision of a historical close. **Run in my inbox** sends the seven ordered practice ticks to a fresh evaluation symbol and delivers the one original alert. The simulated correction appears only in the example.

![Relay showing the selected crossing and a threshold comparison](verification/inspector.png)

For your own streaming rule, choose **Inspect**, select its symbol and start the capture. Select a row in the UTC event log or a point on the chart to inspect its price and condition results. On a phone, expand **Event log** below the chart. **Compare** replays one changed numeric right-hand threshold against the recorded inputs with the same initial alert state. **Create rule from comparison** opens an editable draft.

Captures are opt-in and start with the next committed event. Each trader can inspect one symbol and rule for up to 64 events or 15 minutes. The engine allows 32 captures and 16 comparisons per inspected rule. Captures are temporary and reset on restart. Published inbox alerts remain durable. When a retained candle is revised, the inspector can compare its original closing-tick decision with the effect of revising that interval alone, provided the closing tick is in the capture. Comparisons use the observations available when each tick arrived.

Choose **Create rule** to open the editor. The BTC + RSI example combines a price crossing with a five-minute indicator. **+ Condition** adds a comparison and **+ Group** nests AND/OR conditions. **Activate rule** starts the watch. Active rules, recent alerts and measured engine throughput are visible together on the workspace.

**Live prices** shows the symbols covered by your streaming rules. The chart plots quotes sampled while this workspace is open. Choose a rule preset for a price crossing, daily RSI, earnings surprise or company release. Search by symbol or rule name, filter market and practice activity, and duplicate a rule to edit a copy. Open any alert’s receipt for its condition, measured values and timestamps.

**Crossing replay → Play replay** walks through five synthetic prices. Select a chart point or numbered tick to inspect its receipt. Changing the threshold only updates the isolated preview. **Test in my inbox** creates a practice rule and sends the five prices to its own evaluation symbol through the real API. Repeating the same threshold reuses the rule. The practice feed is labeled in the inbox.

The visual editor supports price, SMA, EMA, RSI, ROC, MACD and Bollinger Bands. For MACD or Bollinger Bands, choose an output line. Use **Condition JSON** for a fundamental or an indicator-to-indicator comparison. Use **Company news release** to watch new announcements. Daily-compatible rules have a **Backtest** action.

![Relay watchlist, active rules and alert inbox](verification/dashboard.png)

## Try a crossing

```sh
base=http://127.0.0.1:8080
curl -sS "$base/users/demo/rules" -H 'Content-Type: application/json' -d \
  '{"name":"Cross 100","symbols":["EVAL:DEMO"],"condition":{"left":{"price":{}},"op":"crosses_above","right":{"value":100}}}'
curl -sS "$base/eval/ticks" \
  -H 'Content-Type: application/json' -d \
  '{"ticks":[{"symbol":"EVAL:DEMO","price":99,"timestamp":"2026-12-12T12:00:00Z"},{"symbol":"EVAL:DEMO","price":101,"timestamp":"2026-12-12T12:00:01Z"},{"symbol":"EVAL:DEMO","price":102,"timestamp":"2026-12-12T12:00:02Z"}]}'
curl -sS "$base/users/demo/alerts"
```

A fresh demo database returns three accepted ticks and one alert at 12:00:01 UTC. In the dashboard, create a price rule for BTC/USD and ETH/USD to follow live quotes. Choose **Backtest** to compare how often each symbol crossed the same threshold. For an earnings rule, use a field such as `earnings.earnings.0.surprise_prc`. Choose **Company news release** to watch new provider announcements after activation.

## How evaluation works

- **Tick lookup.** A symbol index points to its stream rules. Identical predicates share an evaluation across traders. For simple price crossings, two binary searches find the thresholds crossed between the previous and current price. Nested conditions run only for the changed symbol. Each trader’s rule keeps its own armed state.
- **Delivery and recovery.** Real WebSocket prices and `EVAL:` ticks enter the same evaluator. It validates the complete batch, stages state and writes alerts, armed rules, current prices and candle state in one bbolt transaction. Readers can see the alerts as soon as the request succeeds. The client reconnects and resubscribes from persisted rules on startup.
- **Candles and indicators.** A subsequent tick opens the next time bucket and closes the previous candle. Stream SMA, EMA, RSI, MACD, Bollinger Bands and ROC update on closed prices. Real symbols warm up from historical bars. Live alerts use arrival at the WebSocket for `triggered_at`. The provider timestamp selects the candle. An older-minute correction to a retained closing price rebuilds the affected studies without sending a retroactive alert or changing the latest quote. Empty intervals produce no bars. Eval symbols use the supplied timestamp for both the event and the candle. The service retains at most 1,200 closed candles per active frame.
- **Daily data.** Backtests fetch daily prices and parameterized indicator series from Twelve Data, filter closed days, and take the last N available candles for each symbol. A prior price supplies the baseline for a crossing on day one. Fundamental operands traverse arbitrary numeric object or array paths. A missing value makes a comparison false. Daily cutoffs use the previous UTC calendar date. Daily-only rules are evaluated on backtest requests. Live inbox delivery currently covers streaming predicates and company releases.
- **Credits.** A process-wide limiter counts network attempts against 610 REST credits per UTC minute under the event’s accounting. Concurrent identical queries share one upstream request. Daily candles and indicators share a date-keyed cache, fundamentals cache for 24 hours and press releases for one minute. A provider 429 pauses the shared limiter until the next minute.
- **News.** A rule with `{"condition":{"news":{}}}`, a name and symbols polls Twelve Data’s company press releases. Each publication ID, symbol and rule receipt is saved alongside its alert. Existing headlines and repeat polls produce no new notification. The worker reads the provider’s latest page on each poll.

### Indicator outputs and rule intervals

Set `output` on the indicator to select a line. MACD defaults to `macd` and also supports `macd_signal` and `macd_hist`. Bollinger Bands default to `upper_band` and also support `middle_band` and `lower_band`. The API returns 400 for an unknown line of either study. Earlier explicit `component` selectors remain readable.

A rule may combine 1-minute, 5-minute and hourly studies. A daily indicator or fundamental field can be combined with a daily price or other daily operands. Combining an intraday study with a daily indicator or field returns 400 with instructions to split the rule. Older mixed rules can still be listed and deleted. [Organizer clarification](https://github.com/twelvedata/hackathon-backend/commit/2e3823144cdefe625be24935c35fd06313dd95b6)

## Verification

The tests and workload scripts can run without an account except where live comparisons are specified. Run burst tests only against a service you operate. Use a dedicated database to keep generated rules and alerts separate from a demo.

GitHub Actions runs the Go race tests and `go vet` on `main` and on pull requests. The workflow uses local fixtures and has no Twelve Data credentials.

```sh
go test -race ./...
go vet ./...
golangci-lint run ./...
python3 scripts/check_api.py --url http://127.0.0.1:8080
python3 scripts/loadcheck.py --distinct --inspect-burst --url http://127.0.0.1:8080
CHECK_CREDIT_WINDOWS=1 go test -v -count=1 -run TestDailyInstrumentLoad ./internal/sources
python3 scripts/check_indicators.py --url http://127.0.0.1:8080
```

The load generator schedules events at a fixed rate and independently computes expected alerts before sending ticks. It checks identities, trigger times, missing, extra and duplicate deliveries, sender backlog and acknowledgement latency. The optional indicator comparison uses a live API key for 21 market-data calls and replays the same closed BTC/USD candles through the normal eval endpoint. The credit-window test uses a local provider and real UTC minute boundaries.

Run the organizer’s evaluator from its `evals` directory. The published daily expected dates refer to the December 12 event dataset.

```sh
python3 run_evals.py --url "$ENGINE_URL" --save-state state.json
# On the engine host, stop only this contest container and keep its volume.
docker kill --signal KILL market-alerts && docker start market-alerts
python3 run_evals.py --url "$ENGINE_URL" --after-restart state.json
```

Public and independent results are in [the verification record](verification/README.md). Hidden judging results are available only to the organizers.

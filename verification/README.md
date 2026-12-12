# Verification record

The Saturday Go challenge awards points for fully passing each level. At least one of levels 1 and 2 is required. Ties go to code quality, then latency. The organizers run hidden cases and review the code. Their public runner only estimates points for levels 1–3. This audit was run on December 12, 2026, against the Go deployment behind the public HTTPS dashboard and an isolated copy of the same Linux/ARM64 image. The indicator, credit-window and news-fixture results are from the earlier tests described below. [Official brief at the revision reviewed](https://github.com/twelvedata/hackathon-backend/tree/2e3823144cdefe625be24935c35fd06313dd95b6)

## Results by level

| Level | What was checked | Result |
| --- | --- | --- |
| 1 · Daily backtests | All 13 organizer date-and-symbol comparisons, including nested conditions, crossings, prior candles, RSI, SMA and multiple instruments. | 13/13 public checks. |
| 2 · Live stream | The public runner created rules against actual WebSocket prices, checked isolation and asserted alert fields, uniqueness and crossings. | 9/9 public stream checks. |
| 3 · Hard restart | The deployed container received SIGKILL and was relaunched on its original volume. Rules, alert counts and a new live rule were checked. | 3/3 public restart checks. A new live rule fired after recovery. The first committed vendor tick was observed 2.197 seconds after SIGKILL. |
| 4 · Streaming indicators | 30 value comparisons across six studies and three intraday intervals, including each MACD and Bollinger output. A live ETH/USD watch using 20 closed hourly bars produced an upper-band alert within 2.82 seconds of rule registration. | All 30 sample values within the 0.5% tolerance. The largest relative error was below 0.001%. [Measurements](indicator-parity.json) |
| 5 · Stream at scale | 200 users, 4,000 distinct thresholds and 100 symbols. The generator offered 1,000 ticks/s for 20 seconds and 5,000/s for 10 seconds, with 80% of the burst concentrated on one symbol. It independently calculated expected alerts and read the delivered ones through the API. | 70,000/70,000 ticks committed and 10,837/10,837 alerts delivered, with zero misses, duplicates or extras. The inspector captured 64 events on the hot symbol as the burst began. Replay p95 was 24.38 ms and the maximum was 104.29 ms. [Linux load run](stream-load-linux.json) |
| 6 · Fundamentals | Public cases checked array indexes, field-to-field comparisons, RSI combinations and a missing earnings field on an ETF. | 3/3 public comparisons. |
| 7 · Credit pressure | 200 concurrent traders made 4,000 fundamental lookups over 2,000 instruments against a local provider through the production REST client. A separate test returned a non-JSON 429. | Observed 610, 610, 610 and 170 upstream attempts in four UTC minutes. The limiter held through a 429. Daily indicator and fundamental rules run on backtest requests. There is no scheduled daily-rule inbox worker. End-to-end scale across thousands of real-symbol backtests remains unverified. |
| 8 · News and earnings | Earnings were exercised in the public suite. News rules were created through the UI. The news test supplied a historical item and two fresh IDs at the same timestamp, repeated polls and restarted the engine. | Fresh fixture items delivered once across restart. Delivery of a newly published real release was not observed during this audit. |
| 9 · Trader UI | Created and reloaded nested AND/OR rules, selected an indicator output, opened a multi-symbol daily backtest, played and inspected a crossing, used the practice feed, checked delivered alerts, and created/deleted a company-news watch. | Browser interaction checked at 1440 px and 390 px. Both sizes also passed live watchlist selection, all four starter templates, duplication, activity filters, search and receipt inspection through the public dashboard. Manual tick selection, keyboard opening and closing, reduced motion, and delayed or failed replay resources were exercised. Phone width was emulated. [Dashboard](dashboard.png) |

The first pass via the alternate tunnel dropped a rule-creation request. A fresh run through the dashboard URL completed all pre-restart checks. The final public evaluator measured **10 ms median** and **13 ms maximum** from live WebSocket receipt to detection. A previous version used the vendor's minute timestamp for this measurement. The current version keeps that timestamp for candle construction, measures arrival separately, and preserves submitted event times for evaluation ticks. The replay workload lasted 30 seconds. Long-duration memory use and performance across the full market remain unverified.

## Rule inspector

On the public dashboard, both 1440 px and 390 px browser sessions selected events, inspected waiting and blocked comparisons, compared RSI thresholds, opened the resulting rule draft and inspected a corrected candle. Sending the seven practice ticks produced exactly one persisted inbox alert whose ID matched the captured firing. The tests also reopened a capture across a page reload, stopped it, and started a fresh empty capture from a saved streaming rule. The event log was also exercised by keyboard. Selecting the correction showed a timestamp without a new price, and editing a proposed threshold cleared its old preview. Layout checks covered 320–1920 px using browser emulation. The example itself is simulated. [Inspector screenshot](inspector.png)

An integration test rejects an invalid batch without adding trace events, checks isolation, confirms alert IDs and checks the capture limit. The browser flow is reproducible with `python3 scripts/check_inspector_ui.py --url "$ENGINE_URL"` after installing Playwright and Chromium. Set `CHROMIUM_PATH` to use an existing browser binary. A separate regression verifies that revising a close from 99 to 96 changes the historical comparison for event 4 while the original decision stays blocked.

## API coverage

| Public route | Verification |
| --- | --- |
| POST /users/{user_id}/rules | Valid rule returned 201 and an ID. Malformed rules, unknown MACD outputs and nested mixes of intraday indicators with daily data returned 400 with a reason. |
| GET /users/{user_id}/rules | Created rule listed with its full definition. Another test user saw none. |
| DELETE /users/{user_id}/rules/{rule_id} | Returned 204, removed the rule, then returned 404 when repeated. |
| GET /users/{user_id}/quotes | A live rule adds its symbols in alphabetical order. The API returns null until a quote arrives. Daily-only, news-only and evaluation rules stay outside the watchlist. Tested ownership and both quote timestamps. |
| GET /users/{user_id}/alerts | Five anonymous evaluation ticks produced exactly two alerts at the expected event times. The inclusive since boundary, an invalid timestamp and another user's inbox were checked. |
| GET /users/{user_id}/rules/{rule_id}/backtest | Exercised daily, multi-symbol and fundamental cases. Invalid day counts, evaluation symbols and missing rules returned the expected errors. Eight daily MACD/Bollinger selections, including both defaults, matched Twelve Data exactly in all 32 comparisons across four AAPL trigger dates. |
| POST /eval/ticks | Committed an ordered batch with a JSON content type. A real-market symbol and a backward batch were rejected. A subsequent valid tick confirmed that the rejected batch had not advanced the cursor. |
| GET /demo/inspection | Seven deterministic ticks plus one correction. Changing the RSI threshold from 40 to 70 adds exactly one hypothetical alert. An unknown comparison path returns 400. |
| POST, GET, DELETE /users/{user_id}/inspection | Created a selected-rule capture, checked user isolation, compared captured firing IDs to the inbox, then ended the capture and confirmed 404. |
| GET /demo/crossing | Threshold 100 fired on ticks 2 and 5. Threshold 104 fired zero times. An invalid threshold returned 400. |
| GET /healthz, GET /status | Confirmed liveness, counters, feed state and timing telemetry. |
| GET /, /openapi.json and browser assets | Loaded the dashboard, five JavaScript modules, CSS, font and font license through HTTPS. Parsed all fourteen documented API operations. |

Reproduce the endpoint audit with `python3 scripts/check_api.py --url "$ENGINE_URL"`. It uses a temporary trader namespace and removes its rules. [Organizer runner output](public-eval.txt)

## Code review and submission

Go race tests, vet, gofmt and default golangci-lint passed. Tick routing indexes rules by symbol and plain crossing thresholds by price. A bbolt transaction commits each batch alongside alert receipts and rule state. The engine uses standard-library HTTP, testing and structured slog logging. It does not use the brief's optional Gin or Cobra conventions. Adding a new study can still require changes to both validation and calculation.

The public repository contains run instructions, the endpoint schema and these measurements. The preview's uptime depends on the Mac, Docker and the network and the HTTPS tunnels. Video delivery, the submission form, private transcript handoff and the organizers' hidden score are separate from these test results.

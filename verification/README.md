# Verification record

Measured on December 12, 2026. The public checks use an event account, the Twelve Data WebSocket and REST API, and a Docker deployment behind public HTTPS. Replay and credit-pressure checks target isolated services on the same Apple M3 Max.

| Challenge level | Evidence |
| --- | --- |
| 1. Daily backtest | Public evaluator. All 13 date-and-symbol comparisons passed, including multi-symbol rules, nested conditions, RSI and SMA. |
| 2. Live stream | Public evaluator. All nine stream checks passed for price triggers, crossing semantics, isolation, required fields and uniqueness. |
| 3. Crash recovery | Public evaluator. Rules and alert counts survived a hard kill. A newly registered rule fired within the 30-second check. On the final ARM64 container, the first committed vendor tick was visible 1.150 seconds after issuing SIGKILL. |
| 4. Streaming indicators | Thirty comparisons across 1-minute, 5-minute and hourly BTC/USD candles, covering six studies and MACD/Bollinger components. Every sampled output was within the required 0.5%. Maximum relative error was 0.000243%. Each comparison used the same closed input bars at both ends. [Per-component measurements](indicator-parity.json) |
| 5. Stream load | 200 users, 4,000 distinct thresholds, 100 symbols. The native Go process accepted all 70,000 ticks. All 10,837 expected alerts were present exactly once. Detection p95 was 24.07 ms and maximum was 102.03 ms. The generator offered 1,000 ticks/s for 20 seconds, then 5,000 ticks/s for 10 seconds with 80% concentrated on one symbol. [Full native run](stream-load-macos.json) |
| 6. Fundamentals | All three public checks passed, including earnings array paths and missing ETF fields. |
| 7. REST credit pressure | The production REST client served 4,000 lookup requests across 200 concurrent traders and 2,000 distinct instruments. A local upstream observed 610, 610, 610 and 170 calls in four UTC minute windows. A separate 429 test exercised a non-JSON rate-limit response. |
| 8. News and earnings | The event account returned real company releases from the provider. A deterministic restart test verified that historical items were skipped and two distinct new IDs at one publication time were each delivered once across repeated polls. A new real headline arriving during the event has not been observed. |
| 9. Dashboard | A browser created and reloaded a nested AND/OR rule. The BTC and RSI preset opens with an editable five-minute candle interval and an RSI threshold of 40. In the synthetic crossing replay, threshold 100 fires at ticks 2 and 5, a return below 100 rearms the rule and changing the threshold to 104 yields zero alerts. The dashboard also supports multi-symbol backtests and a shared inbox for live and news rules. |

An isolated container running the identical Linux/ARM64 image used by the public preview repeated the 4,000-distinct-threshold workload. It delivered all 10,837 alerts, with 24.71 ms p95 and 104.15 ms maximum latency. Batch acknowledgement p95 was 16.34 ms after the batch was offered. [Full Linux run](stream-load-linux.json)

The local load run uses scheduled event timestamps, an independent crossing count and reads of persisted alerts. Live end-to-end latency also includes the age of the event timestamp when the vendor delivers a WebSocket frame. The service records separately the age on receipt and the time to commit a batch. The latest public evaluator run observed 49.035 s median and 49.262 s maximum from vendor event time to detection. The running service also observed a vendor event age of 55.188 s when a frame was read. The live path exceeded the one-second target in this run. Hidden scores remain the organizers’ decision.

The official runner estimated **25/25** for its daily and stream sections and **15/15** in its separate restart run. These scores cover three levels. All eight validation checks, five CRUD checks and the reachability check also passed. See the main README for reproduction commands.

The updated brief requires anonymous access to the evaluation endpoint. A public HTTPS check posted five ticks with only a JSON content-type header, verified both expected trigger times and distinct alert IDs, and confirmed that a rejected batch did not advance the stream. A real-market symbol was rejected by the evaluation endpoint. [Official brief](https://github.com/twelvedata/hackathon-backend/tree/a2362a20684c62d310cec9b8fb655de5d6fabbf2). The service passed Go race tests, go vet and the default golangci-lint checks.

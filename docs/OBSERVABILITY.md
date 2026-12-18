# Observability

BoGoma watches itself with open formats, so the usual tools work with it.
Everything is in `internal/obs` (no dependencies) and the dashboard's
**Server → Health** and **Server → Runtime** tabs.

| What | Where | Format |
|---|---|---|
| Metrics | `GET /metrics` on the dashboard port | Prometheus text 0.0.4 |
| Traces | Health tab; exported to `observability.otlp_endpoint` | OpenTelemetry OTLP/HTTP JSON |
| Profiles | Runtime tab; `/debug/pprof/` | pprof (`go tool pprof`) |
| Synthetic probe and SLOs | Health tab; `data/probes.jsonl` | JSON lines |
| Connection quality | Health tab; `/api/obs/net` | JSON |

## Metrics

Scrape the dashboard port:

```yaml
scrape_configs:
  - job_name: bogoma
    static_configs:
      - targets: ['your-host:8080']
```

Counters include logins (`bogoma_logins_total{result}`), connections, kills,
drops by kind, deaths, chat lines, games and probe runs; histograms cover
session length, ping round trips and probe latency; gauges cover players by
stage, rooms, packets, memory and goroutines.

## Traces

A trace is one visit. The login gate connection is the root span; the ship
connection that follows from the same address is its child; each stage
(login, ship, block, lobby, game) is a span under its connection, and kills,
deaths, drops, quests and errors are span events. Set
`observability.otlp_endpoint` (Settings tab) to send them to Jaeger, Grafana
Tempo, Honeycomb or an OpenTelemetry Collector, e.g.
`http://localhost:4318/v1/traces`. Jaeger all-in-one accepts OTLP on that port:

```sh
docker run --rm -p 16686:16686 -p 4318:4318 jaegertracing/all-in-one
```

## Synthetic probe and SLOs

A headless Dreamcast (`internal/mockclient`, named `BotProbe`, so it stays out
of player statistics) logs in every `observability.probe_minutes` minutes and
reaches a lobby. Two objectives are measured over 1 hour, 24 hours and 7 days:
the share of probes that succeed (`slo_success_percent`) and the share that
reach the lobby within `slo_latency_ms`. The error budget is the failures the
target allows; the burn rate is how fast they are being used (1× uses the
whole budget over the window).

## Connection quality

The server pings every client (1D) every 15 seconds; the client answers with
1D. The Health tab shows each client's round trip, a smoothed average
(RFC 6298), jitter (RFC 3550) and unanswered pings.

## Profiles

The Runtime tab captures CPU (10 s), heap, allocation and goroutine profiles,
draws them as flame graphs and keeps the last 12 for download. The standard
`/debug/pprof/` endpoints are there too:

```sh
go tool pprof http://your-host:8080/debug/pprof/profile?seconds=10
```

The dashboard has no login, so bind it (`network.dashboard_addr`) to an
address only you can reach.

# ADR 007: OpenTelemetry for Observability

## Status
Accepted

## Context

Production systems require comprehensive observability:
- **Logs**: What happened?
- **Metrics**: How much/many?
- **Traces**: Where did time go?

Legacy approaches used separate tools (e.g., Prometheus scraping + ELK + Jaeger), causing:
- Context switching between tools
- Correlation difficulties (different timestamps, IDs)
- Multiple client libraries to maintain

## Decision

Use **OpenTelemetry** as the unified observability framework with the LGTM stack:

- **L**oki (logs)
- **G**rafana (visualization)
- **T**empo (traces)
- **M**imir (metrics)

Components instrumented:
1. **HTTP layer**: Request duration, rate, errors (RED metrics).
2. **Database layer**: Query duration, connection pool stats.
3. **Business layer**: Segmentations returned per type.
4. **Import layer**: Rows processed, batches completed.

## Consequences

### Positive

- **Single SDK**: One library for logs, metrics, and traces.
- **Vendor neutral**: Can switch backends (Datadog, Honeycomb, etc.).
- **Automatic correlation**: Trace ID in logs, exemplars in metrics.
- **W3C standard**: Interoperability with other services.

### Negative

- Learning curve for OpenTelemetry concepts.
- Additional infrastructure (OTLP collectors).
- Potential performance overhead (minimal with batching).

## Implementation

```go
// Setup providers
tracerProvider := trace.NewTracerProvider(...)
meterProvider := metric.NewMeterProvider(...)
loggerProvider := sdklog.NewLoggerProvider(...)

// Auto-instrumentation
otel.SetTracerProvider(tracerProvider)
otel.SetMeterProvider(meterProvider)

// Custom metrics
meter := otel.Meter("memed")
counter, _ := meter.Int64Counter("business.segmentations.returned")
```

## Data Flow

```
                              OTLP/HTTP (traces, metrics, logs)
┌─────────────┐    ───────────────────────────────────────────▶  ┌─────────────┐
│ Application │                                                  │   LGTM      │
│  (Go SDK)   │                                                  │   Stack     │
└─────────────┘                                                  └─────────────┘
                                                                        │
                                     ┌──────────────────────────────────┼──────────────────────────────────┐
                                     ▼                                  ▼                                  ▼
                                ┌─────────┐                       ┌──────────┐                       ┌──────────┐
                                │  Loki   │                       │  Tempo   │                       │  Mimir   │
                                │ (logs)  │                       │ (traces) │                       │(metrics) │
                                └─────────┘                       └──────────┘                       └──────────┘
```

**Metrics Export Strategy**: Uses OTLP push-based export with periodic reader (5s interval).
Metrics are pushed directly to the OTel Collector via OTLP/HTTP, eliminating the need for
a separate Prometheus scrape endpoint.

## Dashboards

Grafana dashboards created:
1. **API Overview**: RPS, latency percentiles, error rate.
2. **Database Health**: Connection pool, query duration, circuit breaker state.
3. **Business Metrics**: Segmentations by type, user activity.

## References

- [OpenTelemetry Documentation](https://opentelemetry.io/docs/)
- [LGTM Stack](https://grafana.com/go/observabilitycon/2022/observability-lgtm/)
- [OpenTelemetry Go SDK](https://github.com/open-telemetry/opentelemetry-go)

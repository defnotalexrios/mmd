# ADR 008: Service Level Objectives and Error Budgets

## Status
Accepted

## Context

As the Memed API moves to production, we need a framework for:

1. **Measuring reliability**: How do we know if the service is healthy?
2. **Making trade-offs**: When is it safe to deploy? When should we freeze?
3. **Aligning teams**: Engineering, Product, and SRE need shared goals
4. **Prioritizing work**: Should we build features or improve reliability?

Without explicit reliability targets, teams make inconsistent decisions and incidents become more likely.

## Decision

Adopt **Service Level Objectives (SLOs)** with **Error Budgets** as our reliability framework.

### Key Principles

1. **SLOs are targets, not guarantees**: We aim for 99.9%, not 100%.
2. **Error budgets enable velocity**: Acceptable failure rate allows risky changes.
3. **Measure user-facing quality**: Latency, availability, errors from the user perspective.
4. **SLOs drive prioritization**: When the budget is low, focus on reliability.

### SLO Definitions

| Category | SLI | SLO |
|----------|-----|-----|
| Availability | Successful request ratio | 99.9% |
| Latency (p95) | Request duration | < 500ms |
| Latency (p99) | Request duration | < 1000ms |
| Error Rate | 5xx response ratio | < 0.1% |

### Error Budget Calculation

For 99.9% availability SLO:

```
Error Budget = 100% - 99.9% = 0.1%

Monthly budget: 0.1% × 43,200 minutes = 43.2 minutes downtime
Daily budget: 0.1% × 1,440 minutes = 1.44 minutes downtime
```

## Consequences

### Positive

- **Objective reliability discussions**: "Should we deploy?" → "Do we have error budget?".
- **Balanced velocity/stability**: Feature work vs. reliability work is data-driven.
- **Aligned incentives**: Product and Engineering share reliability goals.
- **Predictable operations**: SLOs drive alerting, not individual metrics.

### Negative

- **Initial calibration required**: SLOs may need adjustment based on real data.
- **Education needed**: Teams must understand error budget concepts.
- **Tooling investment**: Requires monitoring, alerting, and dashboard infrastructure.

### Implementation Effort

| Component | Effort | Status |
|-----------|--------|--------|
| SLI metrics | Low | OTel already collecting |
| SLO dashboards | Medium | Grafana templates needed |
| Alerting rules | Medium | Prometheus rules |
| Runbook updates | Low | Document error budget policy |

## Alternatives Considered

### 1. "Five Nines" (99.999%)

**Rejected**: Too expensive for our use case. Would require:
- Multi-region active-active.
- Expensive infrastructure.
- Complex failure handling.

**Rationale**: 99.9% (43 min/month) is sufficient for business needs and cost-effective.

### 2. No Formal SLOs

**Rejected**: Leads to:
- Reactive incident response.
- Inconsistent reliability.
- Feature vs. stability conflicts.

**Rationale**: Explicit SLOs reduce operational toil and improve decision-making.

### 3. SLA with Penalties

**Deferred**: SLAs (contracts with penalties) are for external customers. Start with internal SLOs, graduate to SLAs if needed.

## Implementation Notes

### Metrics Collection

Using OpenTelemetry standard metrics:

```go
// Latency histogram (automatic)
http_server_request_duration_seconds

// Request counter (automatic)  
http_server_request_total
```

### Alerting Strategy

**Multi-window, multi-burn-rate alerts**:

```yaml
# Fast burn: 2% budget in 1 hour
alert: ErrorBudgetFastBurn
expr: (
  sum(rate(http_requests_total[1h])) - sum(rate(http_requests_total{status!~"5.."}[1h]))
) / sum(rate(http_requests_total[1h])) > 0.02

# Slow burn: 5% budget in 6 hours  
alert: ErrorBudgetSlowBurn
expr: (
  sum(rate(http_requests_total[6h])) - sum(rate(http_requests_total{status!~"5.."}[6h]))
) / sum(rate(http_requests_total[6h])) > 0.05
```

### Error Budget Policy

1. **> 50% budget remaining**: Normal operations.
2. **25-50% remaining**: Review risky changes carefully.
3. **< 25% remaining**: Freeze non-critical deployments.
4. **< 10% remaining**: All hands on reliability.

## Success Criteria

We'll know this ADR is successful when:

- [ ] SLO compliance tracked monthly.
- [ ] Error budget drives deployment decisions.
- [ ] Incidents are rare (< 1 per month).
- [ ] Teams reference SLOs in planning discussions.

## References

- [Google SRE Book - Service Level Objectives](https://sre.google/sre-book/service-level-objectives/)
- [Error Budget Policy](https://sre.google/sre-book/error-budget-policy/)
- [Implementing SLOs](https://cloud.google.com/architecture/devops/devops-measurement-slos)

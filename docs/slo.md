# Service Level Objectives (SLOs)

This document defines the Service Level Objectives (SLOs) for the Memed API service. SLOs are the foundation of our reliability engineering practice and guide our operational decisions.

## Overview

| Attribute | Value |
|-----------|-------|
| **Service** | Memed User Segmentation API |
| **Criticality** | High (core business function) |
| **Availability Target** | 99.9% ("three nines") |
| **Error Budget** | 0.1% downtime per month (~43 minutes) |

## Definitions

- **SLI (Service Level Indicator)**: A quantitative measure of service quality
- **SLO (Service Level Objective)**: Target value for an SLI over a time window
- **SLA (Service Level Agreement)**: Business contract based on SLOs (with penalties)
- **Error Budget**: 100% - SLO = acceptable failure rate

## SLIs and SLOs

### 1. Availability

**SLI**: Percentage of valid requests that return a successful HTTP response (2xx, 3xx)

| SLO | Measurement Window | Alert Threshold |
|-----|-------------------|-----------------|
| 99.9% | Rolling 30 days | < 99.95% (fast burn) |

**Calculation**:
```
availability = successful_requests / total_valid_requests
```

**Exclusions**:
- 4xx errors (client errors) - not counted against availability
- 429 errors (rate limiting) - not counted against availability
- 503 errors during planned maintenance windows

### 2. Latency

**SLI**: Distribution of request latency (time to first byte)

| Percentile | SLO | Alert Threshold |
|------------|-----|-----------------|
| p50 (median) | < 50ms | > 100ms |
| p95 | < 500ms | > 750ms |
| p99 | < 1000ms | > 1500ms |

**Calculation**:
```
latency = response_timestamp - request_timestamp
```

**Scopes**:
- `/users/{id}/segmentations` (critical path)
- `/health/ready` (health checks, lower priority)

### 3. Error Rate

**SLI**: Percentage of requests that result in 5xx errors

| SLO | Measurement Window | Alert Threshold |
|-----|-------------------|-----------------|
| < 0.1% | Rolling 5 minutes | > 0.5% |
| < 0.01% | Rolling 24 hours | > 0.1% |

**Calculation**:
```
error_rate = 5xx_requests / total_requests
```

### 4. Throughput

**SLI**: Sustainable request rate per second

| Target | SLO |
|--------|-----|
| Sustained throughput | > 1000 RPS |
| Peak throughput | > 5000 RPS (burstable) |

## Error Budget Policy

### What is an Error Budget?

Error budget = 100% - SLO

For 99.9% availability:
- Monthly error budget: 0.1% of 43,200 minutes = **43.2 minutes**
- Daily error budget: 0.1% of 1440 minutes = **1.44 minutes**

### Error Budget Spending

| Burn Rate | Consequence | Action |
|-----------|-------------|--------|
| 1x (normal) | Within budget | Monitor |
| 2x | Fast burn | Page on-call |
| 10x | Very fast burn | Emergency response |

### Error Budget Decisions

When error budget is exhausted:

1. **Freeze non-critical deployments** until budget recovers
2. **Prioritize reliability work** over features
3. **Escalate to leadership** if trends continue

When error budget is healthy (> 50% remaining):

1. **Normal operations** - deploy at will
2. **Consider risky changes** that might improve performance

## Implementation

### Metric Collection

All SLIs are automatically collected via OpenTelemetry:

```yaml
# metrics
http_server_request_duration_seconds  # Latency SLI
http_server_request_total             # Availability SLI (by status code)
```

### Alerting Rules

```yaml
# High latency alert
- alert: HighLatencyP95
  expr: histogram_quantile(0.95, rate(http_server_request_duration_seconds_bucket[5m])) > 0.5
  for: 5m
  severity: warning

# Error rate alert  
- alert: HighErrorRate
  expr: rate(http_server_request_total{status=~"5.."}[5m]) / rate(http_server_request_total[5m]) > 0.001
  for: 2m
  severity: critical

# Availability burn alert
- alert: ErrorBudgetBurn
  expr: (
    sum(rate(http_server_request_total{status!~"5.."}[1h])) / sum(rate(http_server_request_total[1h])) < 0.999
  ) and (
    sum(rate(http_server_request_total{status!~"5.."}[5m])) / sum(rate(http_server_request_total[5m])) < 0.995
  )
  severity: critical
```

### Dashboards

Grafana dashboards should show:

1. **Current SLO compliance** (this month)
2. **Error budget remaining** (time until exhaustion)
3. **Burn rate** (how fast we're spending budget)
4. **Historical trends** (are we improving?)

## Review Process

### Monthly SLO Review

**Attendees**: Engineering team, Product, SRE

**Agenda**:
1. Review current SLO compliance
2. Analyze error budget spend
3. Discuss any incidents/outages
4. Adjust SLOs if needed (up or down)

### Adjusting SLOs

SLOs should be adjusted when:

- **Consistently exceeding** (> 99.99%) - consider tightening
- **Consistently missing** (< 99%) - consider loosening or investing in reliability
- **Business requirements change** - new SLAs negotiated

**Process**:
1. Propose change with data justification
2. Review impact on error budgets
3. Update monitoring and alerting
4. Communicate to stakeholders

## Dependencies

### Critical Dependencies

| Service | SLO | Impact if Degraded |
|---------|-----|-------------------|
| PostgreSQL | 99.99% | Complete outage (circuit breaker) |
| Network | 99.9% | Latency increase, timeouts |

### Dependency SLO Alignment

Our SLOs cannot exceed our dependencies' SLOs:

- PostgreSQL availability: 99.99%
- Our availability target: 99.9% (below dependency)
- Error budget accounts for dependency failures

## References

- [Google SRE Book - SLOs](https://sre.google/sre-book/service-level-objectives/)
- [Error Budget Policy](https://sre.google/sre-book/error-budget-policy/)
- [OpenTelemetry SLIs](https://opentelemetry.io/docs/concepts/signals/metrics/)

## Changelog

| Date | Change | Author |
|------|--------|--------|
| 2026-02-01 | Initial SLO definition | Platform Team |

/**
 * Alert Trigger Test
 * 
 * Generates sustained load with a controlled error rate to trigger
 * Grafana alerts. This is useful for validating alerting configuration.
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   ERROR_RATE       - Target error rate 0-1 (default: 0.3)
 *   TARGET_DURATION  - Test duration (default: 5m)
 * 
 * Usage:
 *   k6 run k6/k6-alert-trigger.js
 *   ERROR_RATE=0.5 TARGET_DURATION=10m k6 run k6/k6-alert-trigger.js
 */

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Rate, Trend } from 'k6/metrics';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();
const TARGET_ERROR_RATE = parseFloat(__ENV.ERROR_RATE || '0.3');
const TARGET_DURATION = __ENV.TARGET_DURATION || '5m';

// Custom metrics
const targetErrorRate = new Rate('target_error_rate');
const highLatencyCount = new Counter('high_latency_count');

// Invalid user IDs that will trigger errors
const INVALID_USER_IDS = [
  999999999,   // Non-existent user
  -1,          // Invalid negative ID
  0,           // Edge case
  2147483647,  // Max int32
];

// =============================================================================
// Test Options
// =============================================================================

export const options = {
  scenarios: {
    alert_trigger: {
      executor: 'constant-arrival-rate',
      rate: 50,               // 50 iterations per second
      timeUnit: '1s',
      duration: TARGET_DURATION,
      preAllocatedVUs: 10,
      maxVUs: 50,
    },
  },
  thresholds: {
    // Intentionally lenient - we expect some errors
    http_req_duration: ['p(95)<5000'],
    errors: ['rate<1'],
  },
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('ALERT TRIGGER TEST - SETUP');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`Target Error Rate: ${(TARGET_ERROR_RATE * 100).toFixed(0)}%`);
  console.log(`Duration: ${TARGET_DURATION}`);
  console.log('----------------------------------------');
  
  const ready = utils.waitForReady(cfg.apiUrl, 5, 2000);
  if (!ready) {
    console.warn('⚠️ API health check failed - proceeding anyway');
  }
  
  console.log('========================================\n');
  
  return {
    apiUrl: cfg.apiUrl,
    targetErrorRate: TARGET_ERROR_RATE,
  };
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  // Mix of valid and invalid to simulate realistic error rates
  const useInvalidId = Math.random() < setupData.targetErrorRate;
  
  let userId;
  if (useInvalidId) {
    userId = INVALID_USER_IDS[Math.floor(Math.random() * INVALID_USER_IDS.length)];
    targetErrorRate.add(1);
  } else {
    userId = utils.getRandomUserId(cfg.minUserId, cfg.maxUserId);
    targetErrorRate.add(0);
  }
  
  const response = http.get(
    `${setupData.apiUrl}/users/${userId}/segmentations?limit=100`,
    { tags: { name: 'AlertTriggerRequest' } }
  );
  
  // Track if we got the expected error
  const isError = !utils.isSuccess(response.status);
  
  check(response, {
    'request completed': (r) => r.status !== 0,
  });
  
  // Log periodically to show progress
  if (__ITER % 100 === 0) {
    const actualErrorRate = (targetErrorRate.value * 100).toFixed(1);
    console.log(`Progress: ${__ITER} iterations, error rate: ${actualErrorRate}%`);
  }
  
  // Small delay
  sleep(0.01);
}

// Need Counter import
import { Counter } from 'k6/metrics';

// =============================================================================
// Reporting
// =============================================================================

export function handleSummary(data) {
  const metrics = data.metrics;
  
  const actualErrorRate = (metrics.errors?.values?.rate || 0) * 100;
  const targetRate = TARGET_ERROR_RATE * 100;
  const diff = Math.abs(actualErrorRate - targetRate);
  
  let output = '\n========== Alert Trigger Test Results ==========\n\n';
  
  if (metrics.http_reqs && metrics.http_reqs.values) {
    output += `Total requests: ${metrics.http_reqs.values.count || 0}\n`;
    output += `Requests/sec: ${reporting.fmt(metrics.http_reqs.values.rate)}\n\n`;
  }
  
  output += `Target error rate: ${targetRate.toFixed(1)}%\n`;
  output += `Actual error rate: ${actualErrorRate.toFixed(2)}%\n`;
  output += `Variance: ${diff.toFixed(2)}%\n\n`;
  
  if (actualErrorRate > 0.1) {
    output += 'Expected outcome: High Error Rate alert should fire\n';
    output += '(Alert threshold is typically 0.1%)\n\n';
  } else {
    output += 'Warning: Error rate below typical alert threshold\n\n';
  }
  
  if (metrics.http_req_duration && metrics.http_req_duration.values) {
    const p95 = metrics.http_req_duration.values['p(95)'];
    output += `P95 latency: ${reporting.fmt(p95)}ms\n`;
    output += '(Alert threshold is typically 500ms)\n\n';
  }
  
  output += '===============================================\n';
  output += '\nNext steps:\n';
  output += '1. Open Grafana: http://localhost:3001\n';
  output += '2. Navigate to Alerting -> Alert rules\n';
  output += '3. Check alert states (Normal -> Pending -> Firing)\n';
  output += '4. Or query API: curl http://localhost:3001/api/alertmanager/grafana/api/v2/alerts\n';
  
  return {
    'stdout': output,
  };
}

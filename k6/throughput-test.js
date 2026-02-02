/**
 * K6 Throughput Test - Maximum Request Rate Benchmark
 *
 * Tests raw API throughput without think time (sleep).
 * Use this for capacity planning and performance benchmarking.
 *
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   MIN_USER_ID      - Minimum user ID for test data (default: 1)
 *   MAX_USER_ID      - Maximum user ID for test data (default: 50000)
 *   VUS              - Number of virtual users (default: 100)
 *   DURATION         - Test duration (default: 30s)
 *
 * Usage:
 *   k6 run k6/throughput-test.js
 *   MAX_USER_ID=50000 VUS=200 DURATION=60s k6 run k6/throughput-test.js
 */

import http from 'k6/http';
import { check } from 'k6';
import { Rate, Counter } from 'k6/metrics';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();

// Override max user ID for throughput test (default to 50000 if not set)
const maxUserId = parseInt(__ENV.MAX_USER_ID || '50000');
const vus = parseInt(__ENV.VUS || '100');
const duration = __ENV.DURATION || '30s';

// Custom metrics
const errorRate = new Rate('errors');
const serverErrorRate = new Rate('server_errors');
const serverErrorCount = new Counter('server_error_count');

// =============================================================================
// Test Options
// =============================================================================

export const options = {
  scenarios: {
    throughput: {
      executor: 'constant-vus',
      vus: vus,
      duration: duration,
      tags: { test_type: 'throughput' },
    },
  },
  thresholds: {
    // Throughput test thresholds - focus on stability under load
    'server_errors': ['rate==0'],           // Zero 5xx errors
    'server_error_count': ['count==0'],     // Absolute zero 5xx
    'http_req_duration': ['p(95)<500'],     // P95 under 500ms
    'errors': ['rate<0.05'],                // <5% errors (allows some 429s)
  },
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('K6 THROUGHPUT TEST');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`User ID Range: ${cfg.minUserId} - ${maxUserId}`);
  console.log(`Virtual Users: ${vus}`);
  console.log(`Duration: ${duration}`);
  console.log('----------------------------------------');

  // Health check with retries
  const ready = utils.waitForReady(cfg.apiUrl, cfg.healthCheckRetries, 2000);
  if (!ready) {
    throw new Error('API health check failed - aborting test');
  }

  console.log('========================================\n');

  return {
    apiUrl: cfg.apiUrl,
    minUserId: cfg.minUserId,
    maxUserId: maxUserId,
  };
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  const userId = utils.getRandomUserId(setupData.minUserId, setupData.maxUserId);

  // Single request - no pagination, no sleep, maximum throughput
  const response = http.get(
    `${setupData.apiUrl}/users/${userId}/segmentations?limit=100`,
    { tags: { name: 'GetSegmentations' } }
  );

  // Track server errors (stability metric)
  if (utils.isServerError(response.status)) {
    serverErrorRate.add(1);
    serverErrorCount.add(1);
  } else {
    serverErrorRate.add(0);
  }

  // Basic checks
  check(response, {
    'status is 2xx': (r) => utils.isSuccess(r.status),
    'not server error': (r) => !utils.isServerError(r.status),
  });

  // Track error rate
  if (!utils.isSuccess(response.status)) {
    errorRate.add(1);
  } else {
    errorRate.add(0);
  }

  // NO SLEEP - maximum throughput
}

// =============================================================================
// Teardown & Reporting
// =============================================================================

export function handleSummary(data) {
  const iterations = data.metrics.iterations ? data.metrics.iterations.values.count : 0;
  const duration = data.state.testRunDurationMs / 1000;
  const rps = iterations / duration;

  // Calculate key metrics
  const httpReqDuration = data.metrics.http_req_duration || {};
  const avgLatency = httpReqDuration.values ? httpReqDuration.values.avg : 0;
  const p95Latency = httpReqDuration.values ? httpReqDuration.values['p(95)'] : 0;
  const p99Latency = httpReqDuration.values ? httpReqDuration.values['p(99)'] : 0;

  const serverErrors = data.metrics.server_error_count ?
    data.metrics.server_error_count.values.count : 0;

  const summary = `
========== K6 Throughput Test Results ==========

🚀 Throughput:
   requests/sec: ${rps.toFixed(2)}
   total requests: ${iterations}
   duration: ${duration.toFixed(1)}s
   virtual users: ${vus}

📊 Latency:
   avg: ${avgLatency.toFixed(2)}ms
   p95: ${p95Latency.toFixed(2)}ms
   p99: ${p99Latency.toFixed(2)}ms

🛡️ Stability:
   5xx errors: ${serverErrors}
   status: ${serverErrors === 0 ? '✓ STABLE' : '✗ UNSTABLE'}

================================================
`;

  console.log(summary);

  const reportPath = reporting.getReportPath(cfg.reportsDir, cfg.seedSize, 'throughput-test');

  return {
    'stdout': summary,
    [reportPath]: reporting.generateHtmlReport(data, 'K6 Throughput Test'),
  };
}

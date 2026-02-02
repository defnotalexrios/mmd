/**
 * K6 Load Test - Main Performance Test Suite
 * 
 * Tests the API under smoke, load, and stress scenarios.
 * Focuses on stability (zero 5xx errors) over raw throughput.
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   MIN_USER_ID      - Minimum user ID for test data (default: 1)
 *   MAX_USER_ID      - Maximum user ID for test data (auto-detected from SEED_SIZE)
 *   SEED_SIZE        - Seed size: '1m', '10m', or 'manual' (default: manual)
 * 
 * Usage:
 *   k6 run k6/k6-load-test.js
 *   API_URL=http://api:8080 SEED_SIZE=10m k6 run k6/k6-load-test.js
 */

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Rate, Trend, Counter } from 'k6/metrics';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();

// Custom metrics
const errorRate = new Rate('errors');                    // All non-2xx responses
const serverErrorRate = new Rate('server_errors');       // 5xx only (stability metric)
const serverErrorCount = new Counter('server_error_count');
const paginationLatency = new Trend('pagination_latency');

// =============================================================================
// Test Options
// =============================================================================

/**
 * Test scenarios and thresholds.
 * 
 * SLA Targets (from README):
 *   - Latency (p95): < 500ms
 *   - Latency (p99): < 1 second
 *   - Error rate: < 1%
 * 
 * Test thresholds are intentionally stricter than SLAs to catch regressions early:
 *   - Load test p95: < 200ms (2.5x stricter than SLA)
 *   - Load test p99: < 500ms (2x stricter than SLA)
 *   - Stress test: Zero 5xx errors (stability is non-negotiable)
 */
export const options = {
  scenarios: {
    // Smoke test - verify system works before heavier load
    smoke: {
      executor: 'constant-vus',
      vus: 1,
      duration: '10s',
      startTime: '0s',
      tags: { test_type: 'smoke' },
    },
    // Load test - sustained load the system should handle comfortably
    load: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: '15s', target: 20 },   // Ramp up to 20 users
        { duration: '30s', target: 20 },   // Stay at 20 users
        { duration: '10s', target: 0 },    // Ramp down
      ],
      startTime: '15s',
      tags: { test_type: 'load' },
    },
    // Stress test - push beyond normal capacity to verify graceful degradation
    // Success = no 5xx errors (rate limiting 429 is acceptable)
    stress: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: '10s', target: 50 },   // Ramp up to 50 users
        { duration: '20s', target: 50 },   // Stay at 50 users
        { duration: '10s', target: 100 },  // Push to 100 users
        { duration: '20s', target: 100 },  // Stay at 100 users
        { duration: '10s', target: 0 },    // Ramp down
      ],
      startTime: '70s',
      tags: { test_type: 'stress' },
    },
  },
  thresholds: {
    // Load test thresholds - stricter than SLA for early regression detection
    'http_req_duration{test_type:load}': ['p(95)<200', 'p(99)<500'],
    'errors{test_type:load}': ['rate<0.01'],  // <1% errors during load

    // Stress test thresholds - focus on stability, not performance
    // 5xx errors indicate instability - these should NEVER happen
    'server_errors': ['rate==0'],             // Zero server errors (5xx)
    'server_error_count': ['count==0'],       // Absolute zero 5xx

    // Overall thresholds - aligned with documented SLAs
    'http_req_duration': ['p(95)<500', 'p(99)<1000'],
  },
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('K6 LOAD TEST SETUP');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`User ID Range: ${cfg.minUserId} - ${cfg.maxUserId}`);
  console.log(`Seed Size: ${cfg.seedSize}`);
  console.log('----------------------------------------');
  
  // Health check with retries
  const ready = utils.waitForReady(cfg.apiUrl, cfg.healthCheckRetries, 2000);
  if (!ready) {
    throw new Error('API health check failed - aborting test');
  }
  
  // Validate test data range
  if (cfg.maxUserId < cfg.minUserId) {
    throw new Error(`Invalid user ID range: ${cfg.minUserId} - ${cfg.maxUserId}`);
  }
  
  console.log('========================================\n');
  
  return {
    apiUrl: cfg.apiUrl,
    minUserId: cfg.minUserId,
    maxUserId: cfg.maxUserId,
  };
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  const userId = utils.getRandomUserId(setupData.minUserId, setupData.maxUserId);
  
  // Test 1: First page request
  const firstPage = http.get(
    `${setupData.apiUrl}/users/${userId}/segmentations?limit=100`,
    { tags: { name: 'GetSegmentations' } }
  );
  
  // Track server errors (stability metric)
  if (utils.isServerError(firstPage.status)) {
    serverErrorRate.add(1);
    serverErrorCount.add(1);
  } else {
    serverErrorRate.add(0);
  }
  
  // Parse body safely
  const body = utils.safeJsonParse(firstPage);
  
  // Functional checks (429 rate limit is acceptable degradation)
  const success = check(firstPage, {
    'status is 2xx': (r) => utils.isSuccess(r.status),
    'not server error': (r) => !utils.isServerError(r.status),
  });
  
  // Additional checks for successful responses
  if (utils.isSuccess(firstPage.status)) {
    check(firstPage, {
      'has user_id': () => body !== null && body.user_id === userId,
      'response time < 200ms': (r) => r.timings.waiting < 200,  // Use server processing time
    });
  }
  
  // Track error rate
  if (!utils.isSuccess(firstPage.status)) {
    errorRate.add(1);
  } else {
    errorRate.add(0);
  }
  
  // Test 2: Pagination (if next_cursor exists and first request succeeded)
  if (body && body.next_cursor) {
    const nextPage = http.get(
      `${setupData.apiUrl}/users/${userId}/segmentations?cursor=${body.next_cursor}&limit=100`,
      { tags: { name: 'GetSegmentationsPaginated' } }
    );
    
    // Use k6's built-in timing for accurate server-side latency measurement
    // http_req_waiting measures time from request sent to first byte received (TTFB)
    paginationLatency.add(nextPage.timings.waiting);
    
    // Track server errors for pagination
    if (utils.isServerError(nextPage.status)) {
      serverErrorRate.add(1);
      serverErrorCount.add(1);
    } else {
      serverErrorRate.add(0);
    }
    
    check(nextPage, {
      'pagination not server error': (r) => !utils.isServerError(r.status),
    });
    
    if (!utils.isSuccess(nextPage.status)) {
      errorRate.add(1);
    } else {
      errorRate.add(0);
    }
  }
  
  sleep(0.1); // 100ms think time
}

// =============================================================================
// Teardown & Reporting
// =============================================================================

export function handleSummary(data) {
  const reportPath = reporting.getReportPath(cfg.reportsDir, cfg.seedSize, 'load-test');
  
  return {
    'stdout': reporting.generateTextSummary(data, 'K6 Load Test Results'),
    [reportPath]: reporting.generateHtmlReport(data, 'K6 Load Test'),
  };
}

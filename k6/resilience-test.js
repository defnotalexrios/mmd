/**
 * Resilience Test - Circuit Breaker & Rate Limiter Validation
 * 
 * Validates that the API's resilience mechanisms work correctly:
 * - Rate Limiter: Should return 429 when limit exceeded
 * - Circuit Breaker: Should open and return 503 under sustained failure
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   RATE_LIMIT_RPS   - Expected rate limit (default: 2000)
 *   CB_THRESHOLD     - Expected circuit breaker threshold (default: 5)
 * 
 * Usage:
 *   k6 run k6/resilience-test.js
 *   RATE_LIMIT_RPS=1000 k6 run k6/resilience-test.js
 */

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Rate, Counter, Trend } from 'k6/metrics';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();
const RATE_LIMIT_RPS = parseInt(__ENV.RATE_LIMIT_RPS || '2000');
const CB_THRESHOLD = parseInt(__ENV.CB_THRESHOLD || '5');

// Custom metrics
const rateLimitDetected = new Counter('rate_limit_429_count');
const circuitBreakerDetected = new Counter('circuit_breaker_503_count');
const rateLimitLatency = new Trend('rate_limit_response_time');
const cbLatency = new Trend('circuit_breaker_response_time');
const resilienceScore = new Rate('resilience_behavior_correct');

// =============================================================================
// Test Options
// =============================================================================

export const options = {
  scenarios: {
    // Phase 1: Rate limit test - burst of requests
    rate_limit_test: {
      executor: 'shared-iterations',
      vus: 50,
      iterations: 500,
      maxDuration: '30s',
      tags: { test_type: 'rate_limit' },
    },
    // Phase 2: Circuit breaker test - sustained errors
    circuit_breaker_test: {
      executor: 'constant-vus',
      vus: 10,
      duration: '30s',
      startTime: '35s',
      tags: { test_type: 'circuit_breaker' },
    },
  },
  thresholds: {
    // Rate limiting should happen (some 429s expected)
    'rate_limit_429_count': ['count>0'],
    // Circuit breaker should eventually open (503s expected)
    'circuit_breaker_503_count': ['count>0'],
    // Rate limit responses should be fast (not processing the request)
    'rate_limit_response_time': ['p(95)<50'],
    // Circuit breaker responses should be fast fail
    'circuit_breaker_response_time': ['p(95)<50'],
  },
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('RESILIENCE TEST - SETUP');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`Expected Rate Limit: ${RATE_LIMIT_RPS} RPS`);
  console.log(`Circuit Breaker Threshold: ${CB_THRESHOLD} failures`);
  console.log('----------------------------------------');
  
  const ready = utils.waitForReady(cfg.apiUrl, 5, 2000);
  if (!ready) {
    throw new Error('API health check failed - aborting test');
  }
  
  console.log('========================================\n');
  
  return {
    apiUrl: cfg.apiUrl,
    invalidUserIds: [999999999, -1, 0, 2147483647],
  };
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  const scenario = exec.scenario.name;
  
  if (scenario === 'rate_limit_test') {
    executeRateLimitTest(setupData);
  } else if (scenario === 'circuit_breaker_test') {
    executeCircuitBreakerTest(setupData);
  }
}

/**
 * Phase 1: Rate Limit Test
 * Send many requests rapidly to trigger rate limiting.
 */
function executeRateLimitTest(setupData) {
  // Use valid user IDs but send many requests
  const userId = utils.getRandomUserId(cfg.minUserId, Math.min(cfg.maxUserId, 1000));
  
  const response = http.get(
    `${setupData.apiUrl}/users/${userId}/segmentations?limit=50`,
    { tags: { name: 'RateLimitTest' } }
  );
  
  // Check for rate limiting
  if (response.status === 429) {
    rateLimitDetected.add(1);
    rateLimitLatency.add(response.timings.waiting);
    
    check(response, {
      'rate limit returns 429': (r) => r.status === 429,
      'rate limit has retry-after': (r) => r.headers['Retry-After'] !== undefined,
      'rate limit is fast': (r) => r.timings.waiting < 50,
    });
    
    resilienceScore.add(1); // Correct behavior
  } else if (response.status === 200) {
    check(response, {
      'successful request': (r) => r.status === 200,
    });
    resilienceScore.add(1); // Still correct (under limit)
  } else {
    // Unexpected status
    resilienceScore.add(0);
  }
  
  // Minimal sleep to maximize request rate
  sleep(0.001); // 1ms
}

/**
 * Phase 2: Circuit Breaker Test
 * Send requests with invalid user IDs to trigger failures,
 * which should eventually open the circuit breaker.
 */
function executeCircuitBreakerTest(setupData) {
  // Cycle through invalid user IDs to generate failures
  const index = (__ITER || 0) % setupData.invalidUserIds.length;
  const userId = setupData.invalidUserIds[index];
  
  const response = http.get(
    `${setupData.apiUrl}/users/${userId}/segmentations?limit=50`,
    { tags: { name: 'CircuitBreakerTest' } }
  );
  
  // Track circuit breaker opening
  if (response.status === 503) {
    circuitBreakerDetected.add(1);
    cbLatency.add(response.timings.waiting);
    
    check(response, {
      'circuit breaker returns 503': (r) => r.status === 503,
      'circuit breaker is fast': (r) => r.timings.waiting < 50,
      'circuit breaker has correct message': (r) => {
        const body = utils.safeJsonParse(r);
        return body && (body.code === 'SERVICE_UNAVAILABLE' || body.message?.includes('unavailable'));
      },
    });
    
    resilienceScore.add(1); // Correct behavior
  } else if (response.status === 404 || response.status === 400) {
    // Expected errors for invalid IDs (before CB opens)
    check(response, {
      'invalid request returns 4xx': (r) => r.status >= 400 && r.status < 500,
    });
    resilienceScore.add(1);
  } else if (response.status === 429) {
    // Rate limiting still active
    rateLimitDetected.add(1);
    resilienceScore.add(1);
  } else {
    console.log(`Unexpected status: ${response.status}`);
    resilienceScore.add(0);
  }
  
  sleep(0.1); // 100ms between requests
}

// Need to import exec for scenario name
import exec from 'k6/execution';

// =============================================================================
// Reporting
// =============================================================================

export function handleSummary(data) {
  const reportPath = reporting.getReportPath(cfg.reportsDir, cfg.seedSize, 'resilience');
  
  const m = data.metrics;
  const rateLimits = m.rate_limit_429_count?.values?.count || 0;
  const cbOpen = m.circuit_breaker_503_count?.values?.count || 0;
  const resilience = m.resilience_behavior_correct?.values?.rate || 0;
  
  const extraMetrics = {
    'Rate Limit (429)': rateLimits.toString(),
    'Circuit Breaker (503)': cbOpen.toString(),
    'Resilience Score': `${(resilience * 100).toFixed(1)}%`,
  };
  
  // Determine overall status
  let status = 'UNKNOWN';
  let statusIcon = '⚠️';
  if (rateLimits > 0 && cbOpen > 0) {
    status = 'ALL MECHANISMS WORKING';
    statusIcon = '✅';
  } else if (rateLimits > 0 || cbOpen > 0) {
    status = 'PARTIAL';
    statusIcon = '⚠️';
  } else {
    status = 'NO MECHANISMS DETECTED';
    statusIcon = '❌';
  }
  
  const textOutput = `
========== Resilience Test Results ==========

🛡️ Rate Limiting:
   429 responses detected: ${rateLimits} ${rateLimits > 0 ? '✓' : '✗'}
   Avg response time: ${reporting.fmt(m.rate_limit_response_time?.values?.avg)}ms
   
⚡ Circuit Breaker:
   503 responses detected: ${cbOpen} ${cbOpen > 0 ? '✓' : '✗'}
   Avg response time: ${reporting.fmt(m.circuit_breaker_response_time?.values?.avg)}ms
   
📊 Overall:
   Resilience score: ${(resilience * 100).toFixed(1)}%
   Status: ${statusIcon} ${status}

=============================================
`;

  return {
    'stdout': textOutput,
    [reportPath]: reporting.generateHtmlReport(data, 'Resilience Test', extraMetrics),
  };
}

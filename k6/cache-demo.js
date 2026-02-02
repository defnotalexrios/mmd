/**
 * Cache Performance Demo
 * 
 * Demonstrates Redis cache performance improvement:
 * - Cache Miss: ~5ms (database query)
 * - Cache Hit:  ~0.7ms (Redis read)
 * 
 * This version uses proper synchronization to ensure cache population
 * before measuring hits, eliminating the race condition in the original.
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   CACHE_WARMUP_MS  - Time to wait for cache population (default: 1000)
 *   USER_ID          - Specific user ID to test (default: random from range)
 * 
 * Usage:
 *   k6 run k6/cache-demo.js
 *   CACHE_WARMUP_MS=2000 k6 run k6/cache-demo.js
 */

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend, Rate, Counter } from 'k6/metrics';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();
const CACHE_WARMUP_MS = parseInt(__ENV.CACHE_WARMUP_MS || '1000');

// Custom metrics for cache analysis
const cacheMissLatency = new Trend('cache_miss_latency');
const cacheHitLatency = new Trend('cache_hit_latency');
const speedupRatio = new Rate('speedup_ratio');
const cacheConsistency = new Counter('cache_consistency_checks');

export const options = {
  vus: 1,
  iterations: 1,
  summaryTrendStats: ['avg', 'min', 'max', 'p(50)', 'p(95)'],
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('CACHE PERFORMANCE DEMO - SETUP');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`Cache Warmup: ${CACHE_WARMUP_MS}ms`);
  console.log('----------------------------------------');
  
  // Health check
  const ready = utils.waitForReady(cfg.apiUrl, 5, 2000);
  if (!ready) {
    throw new Error('API health check failed - aborting test');
  }
  
  // Select a consistent user ID for the demo
  // Use env-provided or deterministic random based on time
  const userId = __ENV.USER_ID 
    ? parseInt(__ENV.USER_ID)
    : Math.floor(Date.now() / 1000) % (cfg.maxUserId - cfg.minUserId + 1) + cfg.minUserId;
  
  console.log(`Test User ID: ${userId}`);
  console.log('========================================\n');
  
  return { userId };
}

// =============================================================================
// Helper Functions
// =============================================================================

/**
 * Make a request and measure server-side latency accurately.
 * Uses http_req_waiting which measures TTFB (server processing time).
 */
function measureRequest(apiUrl, userId, label) {
  const response = http.get(
    `${apiUrl}/users/${userId}/segmentations?limit=50`,
    { tags: { name: 'GetSegmentations' } }
  );
  
  // Use server processing time (waiting) not total duration
  const latency = response.timings.waiting;
  
  check(response, {
    [`${label} status is 200`]: (r) => r.status === 200,
    [`${label} returns valid data`]: (r) => {
      const body = utils.safeJsonParse(r);
      return body !== null && body.user_id === userId;
    },
  });
  
  return { response, latency };
}

/**
 * Wait for cache to be populated with active polling.
 * Instead of a blind sleep, we poll until we see cache-like performance.
 */
function waitForCachePopulation(apiUrl, userId, maxWaitMs = 5000) {
  const pollInterval = 100; // ms
  const startTime = Date.now();
  
  console.log('⏳ Polling for cache population...');
  
  // Make initial request to populate cache
  const initial = http.get(
    `${apiUrl}/users/${userId}/segmentations?limit=50`,
    { tags: { name: 'CacheWarmup' } }
  );
  
  if (initial.status !== 200) {
    console.error(`❌ Initial request failed: ${initial.status}`);
    return false;
  }
  
  // Poll until we see consistent fast responses or timeout
  let fastResponses = 0;
  const requiredFastResponses = 3;
  const fastThreshold = 2.0; // ms - responses faster than this suggest cache hit
  
  while (Date.now() - startTime < maxWaitMs) {
    const poll = http.get(
      `${apiUrl}/users/${userId}/segmentations?limit=50`,
      { tags: { name: 'CachePoll' } }
    );
    
    if (poll.status === 200 && poll.timings.waiting < fastThreshold) {
      fastResponses++;
      if (fastResponses >= requiredFastResponses) {
        const elapsed = Date.now() - startTime;
        console.log(`✅ Cache ready after ${elapsed}ms (${fastResponses} fast responses)`);
        return true;
      }
    } else {
      fastResponses = 0; // Reset if we get a slow response
    }
    
    // Small sleep between polls
    sleep(pollInterval / 1000);
  }
  
  console.log(`⚠️ Cache warmup timeout after ${maxWaitMs}ms, proceeding anyway`);
  return false;
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  const userId = setupData.userId;
  
  console.log('\n========================================');
  console.log('CACHE PERFORMANCE DEMO');
  console.log('========================================\n');
  
  // Phase 1: Cache Miss (first request, queries database)
  console.log('📦 Phase 1: Cache Miss (Database Query)');
  console.log('----------------------------------------');
  
  // Force cache miss by using cache-busting (unique query param)
  const missStart = Date.now();
  const missResult = http.get(
    `${cfg.apiUrl}/users/${userId}/segmentations?limit=50&_t=${missStart}`,
    { tags: { name: 'CacheMiss' } }
  );
  const missLatency = missResult.timings.waiting;
  
  cacheMissLatency.add(missLatency);
  
  const isValidStatus = missResult.status === 200 || missResult.status === 204;
  console.log(`  Status: ${missResult.status} ${isValidStatus ? '✅' : '❌'}`);
  console.log(`  Server Latency: ${missLatency}ms (TTFB)`);
  console.log(`  Total Duration: ${missResult.timings.duration}ms`);
  console.log('');
  
  if (!isValidStatus) {
    console.error(`❌ Cache miss request failed with status ${missResult.status}, aborting demo`);
    return;
  }
  
  // Phase 2: Wait for cache population with active polling
  const cacheReady = waitForCachePopulation(cfg.apiUrl, userId, CACHE_WARMUP_MS);
  
  if (!cacheReady) {
    console.log('⚠️ Cache may not be fully populated, results may vary');
  }
  
  // Phase 3: Cache Hits (subsequent requests, read from Redis)
  console.log('\n⚡ Phase 3: Cache Hits (Redis Read)');
  console.log('----------------------------------------');
  
  const hitLatencies = [];
  const iterations = 10;
  
  for (let i = 0; i < iterations; i++) {
    const result = measureRequest(cfg.apiUrl, userId, 'cache_hit');
    hitLatencies.push(result.latency);
    cacheHitLatency.add(result.latency);
    
    // Calculate speedup
    const speedup = missLatency / result.latency;
    if (speedup > 1) {
      speedupRatio.add(1);
    }
    
    // Check cache consistency
    const body = utils.safeJsonParse(result.response);
    if (body && body.user_id === userId) {
      cacheConsistency.add(1);
    }
    
    console.log(`  Request ${i + 1}: ${result.latency}ms (speedup: ${speedup.toFixed(1)}x)`);
    sleep(0.05); // 50ms between requests
  }
  
  // Calculate statistics
  const avgHitLatency = hitLatencies.reduce((a, b) => a + b, 0) / hitLatencies.length;
  const minHitLatency = Math.min(...hitLatencies);
  const maxHitLatency = Math.max(...hitLatencies);
  const avgSpeedup = missLatency / avgHitLatency;
  
  console.log('\n========================================');
  console.log('RESULTS');
  console.log('========================================');
  console.log(`\n📊 Cache Miss (Database):`);
  console.log(`   Server Latency: ${missLatency}ms (TTFB)`);
  console.log(`\n📊 Cache Hits (Redis):`);
  console.log(`   Average: ${avgHitLatency.toFixed(2)}ms`);
  console.log(`   Min:     ${minHitLatency}ms`);
  console.log(`   Max:     ${maxHitLatency}ms`);
  console.log(`\n🚀 Performance Improvement:`);
  console.log(`   Speedup: ${avgSpeedup.toFixed(1)}x faster`);
  console.log(`   Time saved: ${(missLatency - avgHitLatency).toFixed(2)}ms per request`);
  
  // Performance classification
  if (avgSpeedup >= 5) {
    console.log(`   Status: ✅ Excellent cache performance`);
  } else if (avgSpeedup >= 3) {
    console.log(`   Status: ⚠️ Good cache performance`);
  } else {
    console.log(`   Status: ❌ Cache may not be working correctly`);
  }
  
  console.log('\n========================================\n');
}

// =============================================================================
// Reporting
// =============================================================================

export function handleSummary(data) {
  const reportPath = reporting.getReportPath(cfg.reportsDir, cfg.seedSize, 'cache-demo');
  
  const miss = data.metrics.cache_miss_latency;
  const hit = data.metrics.cache_hit_latency;
  
  // Calculate speedup for display
  let speedupText = 'N/A';
  let extraMetrics = {};
  
  if (miss?.values?.avg && hit?.values?.avg && hit.values.avg > 0) {
    const speedup = miss.values.avg / hit.values.avg;
    speedupText = `${speedup.toFixed(1)}x`;
    extraMetrics = {
      'Cache Miss (DB)': `${reporting.fmt(miss.values.avg)}ms`,
      'Cache Hit (Redis)': `${reporting.fmt(hit.values.avg)}ms`,
      'Speedup': speedupText,
    };
  }
  
  const textOutput = `
╔════════════════════════════════════════════════════════╗
║          CACHE PERFORMANCE SUMMARY                     ║
╠════════════════════════════════════════════════════════╣
║  Cache Miss (DB):   ${reporting.fmt(miss?.values?.avg).padStart(6)}ms avg                 ║
║  Cache Hit (Redis): ${reporting.fmt(hit?.values?.avg).padStart(6)}ms avg                 ║
║                                                        ║
║  Speedup: ${speedupText.padStart(5)} faster                              ║
╚════════════════════════════════════════════════════════╝
`;
  
  return {
    'stdout': textOutput,
    [reportPath]: reporting.generateHtmlReport(data, 'Cache Performance Demo', extraMetrics),
  };
}

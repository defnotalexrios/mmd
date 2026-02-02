/**
 * Feature Flag Demo
 * 
 * Demonstrates Flipt v2 feature flag functionality:
 * - Check flag status via Flipt API
 * - Verify application behavior with flag ON/OFF
 * - Measure performance impact when caching is enabled
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   FLIPT_URL        - Flipt URL (default: http://localhost:8081)
 *   USER_ID          - Specific user ID to test (default: random)
 * 
 * Usage:
 *   k6 run k6/feature-flag-demo.js
 *   FLIPT_ENABLED=true k6 run k6/feature-flag-demo.js
 */

import http from 'k6/http';
import { check, sleep } from 'k6';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();

export const options = {
  vus: 1,
  iterations: 1,
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('FEATURE FLAG DEMO - SETUP');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`Flipt URL: ${cfg.fliptUrl}`);
  console.log('----------------------------------------');
  
  // Health check on API
  const apiReady = utils.waitForReady(cfg.apiUrl, 5, 2000);
  if (!apiReady) {
    console.error('❌ API health check failed');
    // Don't throw - we can still demo without full functionality
  }
  
  // Select test user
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
 * Check Flipt health and flag status.
 */
function checkFliptStatus() {
  console.log('🔍 Checking Flipt v2 Status...');
  console.log('----------------------------------------');
  
  // Check Flipt health
  const healthRes = http.get(`${cfg.fliptUrl}/health`, {
    timeout: '5s',
    tags: { name: 'FliptHealth' },
  });
  const fliptHealthy = healthRes.status === 200;
  
  console.log(`  Flipt Health: ${fliptHealthy ? '✅ OK' : '❌ Unavailable'}`);
  
  if (!fliptHealthy) {
    console.log('  ⚠️  Flipt not available - API will use fallback behavior');
    return { healthy: false, flagEnabled: false, flagData: null };
  }
  
  // Check feature flag status
  const flagRes = http.get(
    `${cfg.fliptUrl}/api/v1/namespaces/default/flags/enable-redis-cache`,
    { tags: { name: 'FliptFlag' } }
  );
  
  if (flagRes.status === 200) {
    try {
      const flag = JSON.parse(flagRes.body);
      console.log(`  Flag 'enable-redis-cache': ${flag.enabled ? '✅ ENABLED' : '❌ DISABLED'}`);
      console.log(`  Flag Type: ${flag.type || 'N/A'}`);
      console.log(`  Description: ${flag.description || 'N/A'}`);
      return { healthy: true, flagEnabled: flag.enabled, flagData: flag };
    } catch (e) {
      console.log('  ⚠️  Could not parse flag response');
      return { healthy: true, flagEnabled: false, flagData: null };
    }
  } else {
    console.log(`  ⚠️  Could not fetch flag status: ${flagRes.status}`);
    return { healthy: true, flagEnabled: false, flagData: null };
  }
}

/**
 * Test API with current flag configuration.
 */
function testAPIWithFlag(userId, label) {
  console.log(`\n🧪 Testing API (${label})...`);
  console.log('----------------------------------------');

  const res = http.get(
    `${cfg.apiUrl}/users/${userId}/segmentations?limit=50`,
    { tags: { name: 'GetSegmentations' } }
  );
  
  // Use server processing time for accurate measurement
  const latency = res.timings.waiting;
  
  // 204 No Content is valid - user exists but has no segmentations
  const isValidStatus = res.status === 200 || res.status === 204;

  const success = check(res, {
    'API returns valid status': (r) => isValidStatus,
    'API returns correct user (or no content)': (r) => {
      if (r.status === 204) return true; // Valid: no data for user
      const body = utils.safeJsonParse(r);
      return body !== null && body.user_id === userId;
    },
  });

  console.log(`  Status: ${res.status} ${isValidStatus ? '✅' : '❌'}`);
  console.log(`  Server Latency: ${latency}ms (TTFB)`);
  console.log(`  Total Duration: ${res.timings.duration}ms`);

  return { success, latency, response: res, isValidStatus };
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  const userId = setupData.userId;
  
  console.log('\n========================================');
  console.log('FEATURE FLAG DEMO (Flipt v2)');
  console.log('========================================');
  
  // Step 1: Check Flipt status
  const fliptStatus = checkFliptStatus();
  
  // Step 2: Test API behavior
  console.log('\n📊 Current Behavior:');
  console.log('----------------------------------------');
  
  if (!fliptStatus.healthy) {
    console.log('  Mode: Fallback (no feature flags)');
    console.log('  Cache: Controlled by config only');
  } else if (fliptStatus.flagEnabled) {
    console.log('  Mode: Feature Flag Enabled');
    console.log('  Cache: Redis cache active (if Redis available)');
  } else {
    console.log('  Mode: Feature Flag Disabled');
    console.log('  Cache: Disabled (direct DB queries)');
  }
  
  // Step 3: Initial API test
  const test1 = testAPIWithFlag(userId, 'initial request');
  
  if (!test1.isValidStatus) {
    console.error('\n❌ API test failed with invalid status, aborting demo');
    return;
  }
  
  // Step 4: Multiple requests to observe caching behavior
  console.log('\n📈 Performance Comparison:');
  console.log('----------------------------------------');
  
  // Make several requests and compare latencies
  const results = [test1];
  
  for (let i = 2; i <= 3; i++) {
    sleep(0.1); // Small delay between requests
    const test = testAPIWithFlag(userId, `request ${i}`);
    results.push(test);
  }
  
  // Analyze results
  const latencies = results.map(r => r.latency);
  const avgLatency = latencies.reduce((a, b) => a + b, 0) / latencies.length;
  const minLatency = Math.min(...latencies);
  const maxLatency = Math.max(...latencies);
  
  console.log(`\n📊 Statistics (${results.length} requests):`);
  console.log(`   Average: ${avgLatency.toFixed(2)}ms`);
  console.log(`   Min: ${minLatency}ms`);
  console.log(`   Max: ${maxLatency}ms`);
  console.log(`   Variance: ${(maxLatency - minLatency).toFixed(2)}ms`);
  
  // Interpretation
  if (fliptStatus.flagEnabled) {
    console.log('\n✅ Feature flag is ENABLED');
    console.log('   - Subsequent requests should be fast (cached)');
    console.log('   - First request may be slower (cache miss)');
    
    if (results.length >= 2 && results[1].latency < results[0].latency * 0.5) {
      const improvement = ((results[0].latency - results[1].latency) / results[0].latency * 100).toFixed(0);
      console.log(`   📉 Observed ${improvement}% improvement (2nd request vs 1st)`);
      console.log('   ✅ Cache is working correctly!');
    }
  } else {
    console.log('\n❌ Feature flag is DISABLED');
    console.log('   - All requests go to database');
    console.log('   - Latency should be consistent across requests');
    
    const variance = maxLatency - minLatency;
    if (variance < 2) {
      console.log(`   ✅ Low variance (${variance}ms) confirms no caching`);
    }
  }
  
  // Step 5: Summary
  console.log('\n========================================');
  console.log('DEMO COMPLETE');
  console.log('========================================');
  console.log('\n💡 To toggle the flag:');
  console.log('   1. Edit: flipt/features.yaml');
  console.log('   2. Change: enabled: true/false');
  console.log('   3. Restart: docker compose restart flipt');
  console.log('\n🌐 Flipt UI: ' + cfg.fliptUrl);
  console.log('🌐 API Docs: ' + cfg.apiUrl);
  console.log('========================================\n');
}

// =============================================================================
// Reporting
// =============================================================================

export function handleSummary(data) {
  const reportPath = reporting.getReportPath(cfg.reportsDir, cfg.seedSize, 'feature-flag-demo');
  
  const m = data.metrics;
  const checksPass = m.checks?.values?.passes || 0;
  const checksFail = m.checks?.values?.fails || 0;
  const total = checksPass + checksFail;

  const textOutput = `
╔════════════════════════════════════════════════════════╗
║          FEATURE FLAG DEMO SUMMARY                     ║
╠════════════════════════════════════════════════════════╣
║  API URL: ${cfg.apiUrl.padEnd(43)} ║
║  Flipt URL: ${cfg.fliptUrl.padEnd(41)} ║
║  Checks: ${`${checksPass}/${total} passed`.padEnd(44)} ║
╚════════════════════════════════════════════════════════╝
`;

  return {
    'stdout': textOutput,
    [reportPath]: reporting.generateHtmlReport(data, 'Feature Flag Demo'),
  };
}

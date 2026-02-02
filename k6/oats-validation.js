/**
 * OATS Validation Test
 * 
 * Lightweight test to verify OATS (OpenTelemetry) setup is working.
 * Validates traces and metrics are being collected.
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 * 
 * Usage:
 *   k6 run k6/oats-validation.js
 * 
 * This test is designed to work with the OATS docker-compose setup.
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
  iterations: 10,
};

// =============================================================================
// Test Execution
// =============================================================================

export default function () {
  // Test 1: Health endpoint (generates traces)
  const health = http.get(`${cfg.apiUrl}/health/ready`, {
    tags: { name: 'OATS_HealthCheck' },
  });
  
  check(health, {
    'health returns 200': (r) => r.status === 200,
  });
  
  // Test 2: Segmentation endpoint (generates DB traces, business metrics)
  const seg = http.get(`${cfg.apiUrl}/users/1/segmentations`, {
    tags: { name: 'OATS_Segmentation' },
  });
  
  check(seg, {
    'segmentation returns valid status': (r) => r.status === 200 || r.status === 204,
  });
  
  // Small delay to spread telemetry over time
  sleep(0.5);
}

export function handleSummary(data) {
  const m = data.metrics;
  const checksPass = m.checks?.values?.passes || 0;
  const checksFail = m.checks?.values?.fails || 0;
  
  const output = `
╔════════════════════════════════════════════════════════╗
║          OATS VALIDATION SUMMARY                       ║
╠════════════════════════════════════════════════════════╣
║  API URL: ${cfg.apiUrl.padEnd(43)} ║
║  Requests: ${(m.http_reqs?.values?.count || 0).toString().padEnd(42)} ║
║  Checks: ${`${checksPass}/${checksPass + checksFail} passed`.padEnd(44)} ║
╚════════════════════════════════════════════════════════╝

📊 This test generates telemetry data for OATS validation:
   - HTTP server traces
   - Database query traces
   - Business metrics
   - HTTP metrics

📝 Next steps:
   1. Run: mise run oats
   2. Check Grafana: http://localhost:3000
   3. Verify traces in Tempo
   4. Verify metrics in Prometheus
`;
  
  return { 'stdout': output };
}

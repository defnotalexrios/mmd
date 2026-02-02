/**
 * Shared k6 Utilities Module
 * 
 * Common functions and configurations used across all k6 test scripts.
 * Import with: import { config, utils, reporting } from './lib/utils.js';
 */

import http from 'k6/http';
import { check } from 'k6';

// =============================================================================
// Configuration
// =============================================================================

/**
 * Get configuration from environment variables with defaults.
 * This allows tests to be run against different environments without code changes.
 */
function getConfig() {
  // User ID range - auto-detect based on seed size or use explicit values
  const seedSize = __ENV.SEED_SIZE || 'manual';
  const defaultMaxUserId = seedSize === '10m' ? 10000000 : 
                           seedSize === '1m' ? 1000000 : 
                           100000;
  
  return {
    // Base URLs
    apiUrl: __ENV.API_URL || 'http://localhost:8080',
    fliptUrl: __ENV.FLIPT_URL || 'http://localhost:8081',
    
    // User ID range for test data
    minUserId: parseInt(__ENV.MIN_USER_ID || '1'),
    maxUserId: parseInt(__ENV.MAX_USER_ID || defaultMaxUserId.toString()),
    
    // Test metadata
    seedSize: seedSize,
    reportsDir: __ENV.K6_REPORTS_DIR || 'reports/k6',
    
    // Health check settings
    healthCheckTimeout: parseInt(__ENV.HEALTH_CHECK_TIMEOUT || '30000'),
    healthCheckRetries: parseInt(__ENV.HEALTH_CHECK_RETRIES || '5'),
  };
}

// =============================================================================
// Utility Functions
// =============================================================================

/**
 * Generate a random user ID within the configured range.
 * @param {number} min - Minimum user ID (inclusive)
 * @param {number} max - Maximum user ID (inclusive)
 * @returns {number} Random user ID
 */
function getRandomUserId(min, max) {
  return Math.floor(Math.random() * (max - min + 1)) + min;
}

/**
 * Check if response is a server error (5xx).
 * @param {number} status - HTTP status code
 * @returns {boolean} True if 5xx error
 */
function isServerError(status) {
  return status >= 500 && status < 600;
}

/**
 * Check if response is successful (2xx).
 * @param {number} status - HTTP status code
 * @returns {boolean} True if 2xx success
 */
function isSuccess(status) {
  return status >= 200 && status < 300;
}

/**
 * Check if response is a rate limit (429).
 * @param {number} status - HTTP status code
 * @returns {boolean} True if 429 rate limit
 */
function isRateLimit(status) {
  return status === 429;
}

/**
 * Parse JSON response body safely.
 * @param {Object} response - k6 HTTP response object
 * @returns {Object|null} Parsed JSON or null on error
 */
function safeJsonParse(response) {
  if (response.status === 200 && response.body) {
    try {
      return JSON.parse(response.body);
    } catch (e) {
      return null;
    }
  }
  return null;
}

/**
 * Perform health check on API and dependencies.
 * @param {string} apiUrl - Base API URL
 * @returns {Object} Health check result with status and details
 */
function checkHealth(apiUrl) {
  const healthEndpoints = [
    { name: 'API Health', url: `${apiUrl}/health` },
    { name: 'API Live', url: `${apiUrl}/health/live` },
    { name: 'API Ready', url: `${apiUrl}/health/ready` },
  ];
  
  const results = {
    healthy: true,
    services: {},
  };
  
  for (const endpoint of healthEndpoints) {
    const res = http.get(endpoint.url, { 
      timeout: '5s',
      tags: { name: 'HealthCheck' },
    });
    const healthy = res.status === 200;
    results.services[endpoint.name] = {
      status: res.status,
      healthy: healthy,
    };
    if (!healthy) {
      results.healthy = false;
    }
  }
  
  return results;
}

/**
 * Wait for API to be ready with retries.
 * @param {string} apiUrl - Base API URL
 * @param {number} maxRetries - Maximum retry attempts
 * @param {number} delayMs - Delay between retries in milliseconds
 * @returns {boolean} True if API became ready
 */
function waitForReady(apiUrl, maxRetries = 5, delayMs = 2000) {
  console.log(`⏳ Waiting for API to be ready at ${apiUrl}...`);
  
  for (let i = 0; i < maxRetries; i++) {
    const health = checkHealth(apiUrl);
    if (health.healthy) {
      console.log('✅ API is ready');
      return true;
    }
    
    if (i < maxRetries - 1) {
      console.log(`  Attempt ${i + 1}/${maxRetries} failed, retrying in ${delayMs}ms...`);
      // Use sleep if available (in default function), otherwise just continue
      if (typeof sleep !== 'undefined') {
        sleep(delayMs / 1000);
      }
    }
  }
  
  console.error('❌ API failed to become ready');
  return false;
}

// =============================================================================
// Reporting Functions
// =============================================================================

/**
 * Format a number with fixed decimal places safely.
 * @param {number|null} val - Value to format
 * @param {number} decimals - Number of decimal places
 * @returns {string} Formatted number or 'N/A'
 */
function fmt(val, decimals = 2) {
  return val != null ? val.toFixed(decimals) : 'N/A';
}

/**
 * Generate timestamp string for filenames.
 * @returns {string} ISO timestamp safe for filenames
 */
function getTimestamp() {
  return new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19);
}

/**
 * Generate report file path.
 * @param {string} reportsDir - Base reports directory
 * @param {string} seedSize - Seed size identifier
 * @param {string} testName - Test name prefix
 * @param {string} ext - File extension
 * @returns {string} Full report path
 */
function getReportPath(reportsDir, seedSize, testName, ext = 'html') {
  return `${reportsDir}/${seedSize}/${testName}-${getTimestamp()}.${ext}`;
}

/**
 * Generate standard HTML report.
 * @param {Object} data - k6 data object from handleSummary
 * @param {string} title - Report title
 * @param {Object} extraMetrics - Optional extra metrics to display
 * @returns {string} HTML report content
 */
function generateHtmlReport(data, title, extraMetrics = {}) {
  const m = data.metrics;
  const ts = new Date().toISOString();
  
  const reqCount = m.http_reqs?.values?.count || 0;
  const reqRate = fmt(m.http_reqs?.values?.rate);
  const durAvg = fmt(m.http_req_duration?.values?.avg);
  const durP95 = fmt(m.http_req_duration?.values['p(95)']);
  const durP99 = fmt(m.http_req_duration?.values['p(99)']);
  const errRate = fmt((m.errors?.values?.rate || 0) * 100, 4);
  const serverErrs = m.server_error_count?.values?.count || 0;
  const checksPass = m.checks?.values?.passes || 0;
  const checksFail = m.checks?.values?.fails || 0;
  
  // Build extra metrics HTML if provided
  let extraHtml = '';
  if (Object.keys(extraMetrics).length > 0) {
    extraHtml = '<div class="card"><h2>Custom Metrics</h2>';
    for (const [key, value] of Object.entries(extraMetrics)) {
      extraHtml += `<div class="metric"><span class="label">${key}</span><span class="value">${value}</span></div>`;
    }
    extraHtml += '</div>';
  }
  
  return `<!DOCTYPE html>
<html><head><meta charset="UTF-8"><title>${title}</title>
<style>
body{font-family:system-ui;background:#0f172a;color:#f1f5f9;padding:2rem;margin:0}
.container{max-width:900px;margin:0 auto}
h1{color:#3b82f6;margin-bottom:.5rem}
.ts{color:#64748b;font-size:.875rem;margin-bottom:2rem}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:1rem}
.card{background:#1e293b;border-radius:8px;padding:1.25rem}
.card h2{font-size:.75rem;text-transform:uppercase;color:#64748b;margin:0 0 1rem}
.metric{display:flex;justify-content:space-between;padding:.5rem 0;border-bottom:1px solid #334155}
.metric:last-child{border:none}
.label{color:#94a3b8}
.value{font-weight:600;font-variant-numeric:tabular-nums}
.pass{color:#22c55e}.fail{color:#ef4444}
.big{font-size:2rem;font-weight:700;color:#3b82f6}
.warning{color:#f59e0b}
</style></head>
<body><div class="container">
<h1>${title}</h1><p class="ts">Generated: ${ts}</p>
<div class="grid">
<div class="card"><h2>Requests</h2>
<div class="big">${reqCount}</div>
<div class="metric"><span class="label">Rate</span><span class="value">${reqRate}/s</span></div></div>
<div class="card"><h2>Response Time</h2>
<div class="metric"><span class="label">Avg</span><span class="value">${durAvg}ms</span></div>
<div class="metric"><span class="label">P95</span><span class="value">${durP95}ms</span></div>
<div class="metric"><span class="label">P99</span><span class="value">${durP99}ms</span></div></div>
<div class="card"><h2>Errors</h2>
<div class="metric"><span class="label">5xx</span><span class="value ${serverErrs === 0 ? 'pass' : 'fail'}">${serverErrs}</span></div>
<div class="metric"><span class="label">Error Rate</span><span class="value ${parseFloat(errRate) < 1 ? 'pass' : 'fail'}">${errRate}%</span></div></div>
<div class="card"><h2>Checks</h2>
<div class="metric"><span class="label">Passed</span><span class="value pass">${checksPass}</span></div>
<div class="metric"><span class="label">Failed</span><span class="value ${checksFail > 0 ? 'fail' : ''}">${checksFail}</span></div></div>
${extraHtml}
</div></div></body></html>`;
}

/**
 * Generate standardized text summary for console output.
 * @param {Object} data - k6 data object
 * @param {string} title - Summary title
 * @returns {string} Formatted text summary
 */
function generateTextSummary(data, title) {
  const metrics = data.metrics;
  
  let output = `\n========== ${title} ==========\n\n`;
  
  // HTTP metrics
  if (metrics.http_req_duration && metrics.http_req_duration.values) {
    const v = metrics.http_req_duration.values;
    output += '📊 HTTP Request Duration:\n';
    output += `   avg: ${fmt(v.avg)}ms\n`;
    output += `   min: ${fmt(v.min)}ms\n`;
    output += `   max: ${fmt(v.max)}ms\n`;
    output += `   p90: ${fmt(v['p(90)'])}ms\n`;
    output += `   p95: ${fmt(v['p(95)'])}ms\n`;
    output += `   p99: ${fmt(v['p(99)'])}ms\n\n`;
  }
  
  if (metrics.http_reqs && metrics.http_reqs.values) {
    output += '📈 Throughput:\n';
    output += `   total requests: ${metrics.http_reqs.values.count || 0}\n`;
    output += `   requests/sec: ${fmt(metrics.http_reqs.values.rate)}\n\n`;
  }
  
  // Stability metrics
  output += '🛡️ Stability:\n';
  if (metrics.server_error_count && metrics.server_error_count.values) {
    const count = metrics.server_error_count.values.count || 0;
    output += `   5xx errors: ${count} ${count === 0 ? '✓' : '✗ UNSTABLE'}\n`;
  } else {
    output += `   5xx errors: 0 ✓\n`;
  }
  if (metrics.server_errors && metrics.server_errors.values) {
    output += `   5xx rate: ${(metrics.server_errors.values.rate * 100).toFixed(4)}%\n`;
  }
  output += '\n';
  
  if (metrics.errors && metrics.errors.values) {
    output += '❌ Error Rate (non-2xx):\n';
    output += `   ${((metrics.errors.values.rate || 0) * 100).toFixed(4)}%\n\n`;
  }
  
  // Checks
  if (metrics.checks && metrics.checks.values) {
    const passed = metrics.checks.values.passes || 0;
    const failed = metrics.checks.values.fails || 0;
    const total = passed + failed;
    output += '✅ Checks:\n';
    output += `   passed: ${passed}/${total} (${total > 0 ? ((passed/total)*100).toFixed(2) : 0}%)\n\n`;
  }
  
  output += '========================================\n';
  
  return output;
}

// =============================================================================
// Exports
// =============================================================================

export const config = {
  get: getConfig,
};

export const utils = {
  getRandomUserId,
  isServerError,
  isSuccess,
  isRateLimit,
  safeJsonParse,
  checkHealth,
  waitForReady,
};

export const reporting = {
  fmt,
  getTimestamp,
  getReportPath,
  generateHtmlReport,
  generateTextSummary,
};

// Default export for convenience
export default { config, utils, reporting };

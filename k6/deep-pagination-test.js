/**
 * Deep Pagination Stress Test
 * 
 * Tests cursor-based pagination performance at depth.
 * Validates that pagination remains efficient even when traversing
 * many pages deep into large user segmentation datasets.
 * 
 * Environment Variables:
 *   API_URL          - API base URL (default: http://localhost:8080)
 *   MIN_USER_ID      - Minimum user ID (default: 1)
 *   MAX_USER_ID      - Maximum user ID (auto-detected)
 *   MAX_PAGES        - Maximum pages to traverse per user (default: 20)
 *   DEPTH_TARGET     - Target pagination depth (default: 10)
 * 
 * Usage:
 *   k6 run k6/deep-pagination-test.js
 *   MAX_PAGES=50 DEPTH_TARGET=25 k6 run k6/deep-pagination-test.js
 */

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend, Rate, Counter } from 'k6/metrics';
import { config, utils, reporting } from './lib/utils.js';

// =============================================================================
// Configuration
// =============================================================================

const cfg = config.get();
const MAX_PAGES = parseInt(__ENV.MAX_PAGES || '20');
const DEPTH_TARGET = parseInt(__ENV.DEPTH_TARGET || '10');

// Custom metrics
const pageDepthLatency = new Trend('page_depth_latency');
const pagesTraversed = new Counter('pages_traversed');
const depthReached = new Counter('depth_reached');
const incompletePagination = new Rate('incomplete_pagination');
const cursorChainErrors = new Counter('cursor_chain_errors');

// =============================================================================
// Test Options
// =============================================================================

export const options = {
  scenarios: {
    // Test deep pagination with a few concurrent users
    deep_pagination: {
      executor: 'constant-vus',
      vus: 3,
      duration: '2m',
      tags: { test_type: 'deep_pagination' },
    },
  },
  thresholds: {
    // Pagination should remain fast even at depth
    'page_depth_latency': ['p(95)<100', 'p(99)<200'],
    // Cursor chain should not break
    'cursor_chain_errors': ['count==0'],
    // Most users should complete pagination
    'incomplete_pagination': ['rate<0.1'],
  },
};

// =============================================================================
// Setup
// =============================================================================

export function setup() {
  console.log('\n========================================');
  console.log('DEEP PAGINATION TEST - SETUP');
  console.log('========================================');
  console.log(`API URL: ${cfg.apiUrl}`);
  console.log(`User ID Range: ${cfg.minUserId} - ${cfg.maxUserId}`);
  console.log(`Max Pages: ${MAX_PAGES}, Depth Target: ${DEPTH_TARGET}`);
  console.log('----------------------------------------');
  
  const ready = utils.waitForReady(cfg.apiUrl, 5, 2000);
  if (!ready) {
    throw new Error('API health check failed - aborting test');
  }
  
  console.log('========================================\n');
  
  return {
    apiUrl: cfg.apiUrl,
    minUserId: cfg.minUserId,
    maxUserId: cfg.maxUserId,
    maxPages: MAX_PAGES,
    depthTarget: DEPTH_TARGET,
  };
}

// =============================================================================
// Test Execution
// =============================================================================

export default function (setupData) {
  const userId = utils.getRandomUserId(setupData.minUserId, setupData.maxUserId);
  let cursor = null;
  let pageCount = 0;
  let hasMorePages = true;
  
  // Traverse pagination chain
  while (hasMorePages && pageCount < setupData.maxPages) {
    pageCount++;
    
    // Build URL
    let url = `${setupData.apiUrl}/users/${userId}/segmentations?limit=50`;
    if (cursor) {
      url += `&cursor=${cursor}`;
    }
    
    const response = http.get(url, {
      tags: { 
        name: pageCount === 1 ? 'FirstPage' : 'PaginatedRequest',
        page_depth: pageCount.toString(),
      },
    });
    
    // Track latency at depth
    pageDepthLatency.add(response.timings.waiting);
    pagesTraversed.add(1);
    
    // Check for errors
    if (utils.isServerError(response.status)) {
      cursorChainErrors.add(1);
      console.error(`❌ Server error at page ${pageCount}: ${response.status}`);
      break;
    }
    
    // Validate response
    const success = check(response, {
      [`page ${pageCount} status is 200`]: (r) => r.status === 200,
      [`page ${pageCount} has valid body`]: (r) => {
        const body = utils.safeJsonParse(r);
        return body !== null && body.user_id === userId;
      },
    });
    
    if (!success) {
      cursorChainErrors.add(1);
      break;
    }
    
    // Parse body and get next cursor
    const body = utils.safeJsonParse(response);
    
    if (body && body.next_cursor) {
      cursor = body.next_cursor;
      
      // Track depth milestone
      if (pageCount === setupData.depthTarget) {
        depthReached.add(1);
        console.log(`✅ User ${userId} reached depth ${pageCount}`);
      }
    } else {
      hasMorePages = false;
      
      // Check if we exhausted data naturally or hit the limit
      if (pageCount < setupData.maxPages) {
        console.log(`📄 User ${userId} pagination complete at page ${pageCount}`);
      } else {
        incompletePagination.add(1);
        console.log(`⚠️ User ${userId} hit max pages (${pageCount})`);
      }
    }
    
    // Small delay between pages (realistic user behavior)
    sleep(0.05 + Math.random() * 0.1); // 50-150ms
  }
  
  // Final metrics
  if (pageCount >= setupData.depthTarget) {
    depthReached.add(1);
  }
}

// =============================================================================
// Reporting
// =============================================================================

export function handleSummary(data) {
  const reportPath = reporting.getReportPath(cfg.reportsDir, cfg.seedSize, 'deep-pagination');
  
  const m = data.metrics;
  const pagesCount = m.pages_traversed?.values?.count || 0;
  const depthCount = m.depth_reached?.values?.count || 0;
  const cursorErrors = m.cursor_chain_errors?.values?.count || 0;
  const incomplete = m.incomplete_pagination?.values?.rate || 0;
  
  const extraMetrics = {
    'Pages Traversed': pagesCount.toString(),
    'Target Depth Reached': depthCount.toString(),
    'Cursor Chain Errors': cursorErrors.toString(),
    'Incomplete Pagination': `${(incomplete * 100).toFixed(1)}%`,
  };
  
  const textOutput = `
========== Deep Pagination Test Results ==========

📊 Pagination Metrics:
   Total pages traversed: ${pagesCount}
   Target depth reached: ${depthCount} times
   
🔍 Quality Checks:
   Cursor chain errors: ${cursorErrors} ${cursorErrors === 0 ? '✓' : '✗'}
   Incomplete pagination: ${(incomplete * 100).toFixed(1)}%
   
⚡ Latency at Depth:
   p95: ${reporting.fmt(m.page_depth_latency?.values?.['p(95)'])}ms
   p99: ${reporting.fmt(m.page_depth_latency?.values?.['p(99)'])}ms

==================================================
`;

  return {
    'stdout': textOutput,
    [reportPath]: reporting.generateHtmlReport(data, 'Deep Pagination Test', extraMetrics),
  };
}

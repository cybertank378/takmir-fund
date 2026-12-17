import http from 'k6/http';
import { check, sleep } from 'k6';
import { Counter, Trend } from 'k6/metrics';

// =============================================================================
// MasjidFin / TakmirFund - Ramadan 10x Peak Load Test (k6)
// =============================================================================
// Targets (docs/REQUIREMENT.md NFR):
//   - Read (GET /api/v1/public/{slug}/tv-summary): P95 < 100ms
//   - Write (POST /api/v1/public/{slug}/donations & /api/v1/ledger/transactions/income):
//       P95 < 250ms, 0% HTTP 5xx errors
//
// Usage:
//   k6 run -e BASE_URL=http://localhost:2000 \
//          -e TENANT_SLUG=al-ikhlas \
//          -e CAMPAIGN_ID=<uuid> \
//          -e CASH_ACCOUNT_ID=<uuid> \
//          -e REVENUE_ACCOUNT_ID=<uuid> \
//          -e FUND_ID=<uuid> \
//          -e SESSION_COOKIE=takmir_session=<jwt> \
//          tests/load/ramadan_spike.js
// =============================================================================

const BASE_URL = __ENV.BASE_URL || 'http://localhost:2000';
const TENANT_SLUG = __ENV.TENANT_SLUG || 'al-ikhlas';
const CAMPAIGN_ID = __ENV.CAMPAIGN_ID || '01950000-0000-7000-8000-000000000001';
const FUND_ID = __ENV.FUND_ID || '01950000-0000-7000-8000-000000000002';
const CASH_ACCOUNT_ID = __ENV.CASH_ACCOUNT_ID || '01950000-0000-7000-8000-000000000003';
const REVENUE_ACCOUNT_ID = __ENV.REVENUE_ACCOUNT_ID || '01950000-0000-7000-8000-000000000004';
const SESSION_COOKIE = __ENV.SESSION_COOKIE || '';

const server5xxErrors = new Counter('server_5xx_errors');
const readDuration = new Trend('read_tv_summary_duration', true);
const writeDuration = new Trend('write_transaction_duration', true);

export const options = {
  scenarios: {
    // Skenario Read: 10x lonjakan akses TV Display Masjid (Jumat / Ramadan)
    read_tv_summary: {
      executor: 'ramping-arrival-rate',
      exec: 'readTVSummary',
      startRate: 20,
      timeUnit: '1s',
      preAllocatedVUs: 50,
      maxVUs: 200,
      stages: [
        { duration: '30s', target: 50 },   // normal traffic
        { duration: '1m', target: 200 },   // 10x Ramadan peak spike
        { duration: '30s', target: 20 },   // cooldown
      ],
    },
    // Skenario Write: Inisiasi donasi publik & pencatatan transaksi ledger dengan Idempotency-Key unik
    write_donations_and_ledger: {
      executor: 'ramping-arrival-rate',
      exec: 'writeTransactions',
      startRate: 5,
      timeUnit: '1s',
      preAllocatedVUs: 30,
      maxVUs: 120,
      stages: [
        { duration: '30s', target: 15 },
        { duration: '1m', target: 50 },    // 10x Ramadan peak write spike
        { duration: '30s', target: 5 },
      ],
    },
  },
  thresholds: {
    'http_req_duration{scenario:read_tv_summary}': ['p(95)<100'],
    'http_req_duration{scenario:write_donations_and_ledger}': ['p(95)<250'],
    read_tv_summary_duration: ['p(95)<100'],
    write_transaction_duration: ['p(95)<250'],
    server_5xx_errors: ['count==0'],
  },
};

function uniqueIdempotencyKey(prefix) {
  return `${prefix}-${__VU}-${__ITER}-${Date.now()}-${Math.floor(Math.random() * 1e9)}`;
}

export function readTVSummary() {
  const url = `${BASE_URL}/api/v1/public/${TENANT_SLUG}/tv-summary`;
  const res = http.get(url, {
    headers: { Accept: 'application/json' },
    tags: { endpoint: 'tv_summary' },
  });

  readDuration.add(res.timings.duration);
  if (res.status >= 500) {
    server5xxErrors.add(1);
  }

  check(res, {
    'tv-summary status is 200 or 429': (r) => r.status === 200 || r.status === 429,
    'tv-summary no 5xx error': (r) => r.status < 500,
    'tv-summary latency < 100ms': (r) => r.timings.duration < 100,
  });

  sleep(0.1);
}

export function writeTransactions() {
  // 1. Inisiasi donasi publik (QRIS) dengan Idempotency-Key unik
  const donationPayload = JSON.stringify({
    campaign_id: CAMPAIGN_ID,
    donor_name: 'Hamba Allah',
    donor_email: 'donatur@example.com',
    is_anonymous: true,
    amount: 50000, // int64 Rupiah (Rp 50.000)
    payment_method: 'QRIS',
  });

  const donRes = http.post(
    `${BASE_URL}/api/v1/public/${TENANT_SLUG}/donations`,
    donationPayload,
    {
      headers: {
        'Content-Type': 'application/json',
        'Idempotency-Key': uniqueIdempotencyKey('don'),
      },
      tags: { endpoint: 'public_donation' },
    }
  );

  writeDuration.add(donRes.timings.duration);
  if (donRes.status >= 500) {
    server5xxErrors.add(1);
  }

  check(donRes, {
    'donation write no 5xx': (r) => r.status < 500,
    'donation latency < 250ms': (r) => r.timings.duration < 250,
  });

  // 2. Pencatatan pemasukan ledger (jika SESSION_COOKIE disediakan)
  if (SESSION_COOKIE) {
    const incomePayload = JSON.stringify({
      fund_id: FUND_ID,
      cash_account_id: CASH_ACCOUNT_ID,
      revenue_account_id: REVENUE_ACCOUNT_ID,
      amount: 100000, // int64 Rupiah (Rp 100.000)
      description: 'Infaq Kotak Amal Tarawih',
      transaction_date: new Date().toISOString().slice(0, 10),
    });

    const ledgerRes = http.post(
      `${BASE_URL}/api/v1/ledger/transactions/income`,
      incomePayload,
      {
        headers: {
          'Content-Type': 'application/json',
          'Cookie': SESSION_COOKIE,
          'Idempotency-Key': uniqueIdempotencyKey('inc'),
        },
        tags: { endpoint: 'ledger_income' },
      }
    );

    writeDuration.add(ledgerRes.timings.duration);
    if (ledgerRes.status >= 500) {
      server5xxErrors.add(1);
    }

    check(ledgerRes, {
      'ledger income no 5xx': (r) => r.status < 500,
      'ledger income latency < 250ms': (r) => r.timings.duration < 250,
    });
  }

  sleep(0.1);
}

import http from 'k6/http';
import { check, sleep } from 'k6';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:3001';
const AUTH_TOKEN = __ENV.AUTH_TOKEN || '';
const MODE = __ENV.MODE || 'go'; // 'node' hits /api/reviews, 'go' hits /api/reviews/my

export const options = {
  vus: 20,
  duration: '15s',
};

export default function () {
  const url = MODE === 'node'
    ? `${BASE_URL}/api/reviews`
    : `${BASE_URL}/api/reviews/my`;

  const headers = MODE === 'go' && AUTH_TOKEN
    ? { Authorization: `Bearer ${AUTH_TOKEN}` }
    : {};

  const res = http.get(url, { headers });
  check(res, {
    'status is 200': (r) => r.status === 200,
    'is array': (r) => Array.isArray(r.json()),
  });

  sleep(0.05);
}

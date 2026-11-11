import http from 'k6/http';
import { check } from 'k6';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:3001';

// Valid HS256 JWT format signed with a non-matching secret to stress full HMAC verification & HTTP pipeline
const INVALID_JWT = 'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJpZCI6IjY1YTAwMDAwMDAwMDAwMDAwMDAwMDAwMSIsInVzZXJuYW1lIjoic291cmlzaCIsImlhdCI6MTcwMDAwMDAwMCwiZXhwIjoyMDAwMDAwMDAwfQ.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c';

export const options = {
  stages: [
    { duration: '3s', target: 50 },
    { duration: '12s', target: 150 },
    { duration: '2s', target: 0 },
  ],
};

export default function () {
  const res = http.get(`${BASE_URL}/api/chat/conversations`, {
    headers: {
      Origin: 'http://localhost:5173',
      Authorization: `Bearer ${INVALID_JWT}`,
    },
  });

  check(res, {
    'status is 401': (r) => r.status === 401,
  });
}

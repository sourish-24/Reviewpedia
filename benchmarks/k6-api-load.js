import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend } from 'k6/metrics';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:3001';
const AUTH_TOKEN = __ENV.AUTH_TOKEN || '';
const TARGET = __ENV.TARGET || 'unknown';
const OUT_DIR = __ENV.OUT_DIR || 'benchmarks/results';

const reviewsFeedTrend = new Trend('endpoint_reviews_feed_ms', true);
const reviewsSearchTrend = new Trend('endpoint_reviews_search_ms', true);
const reviewsCategoryTrend = new Trend('endpoint_reviews_category_ms', true);
const reviewDetailTrend = new Trend('endpoint_review_detail_ms', true);
const authMeTrend = new Trend('endpoint_auth_me_ms', true);
const userProfileTrend = new Trend('endpoint_user_profile_ms', true);

export const options = {
  stages: [
    { duration: '5s', target: 15 },  // Warm-up connection pools
    { duration: '15s', target: 40 }, // Ramp up to moderate concurrency
    { duration: '20s', target: 80 }, // Sustained peak concurrency
    { duration: '5s', target: 0 },   // Cool-down
  ],
  thresholds: {
    http_req_failed: ['rate<0.05'],
  },
};

export default function () {
  const roll = Math.random();
  const headers = AUTH_TOKEN ? { Authorization: `Bearer ${AUTH_TOKEN}` } : {};

  if (roll < 0.15) {
    // 15%: Full map feed (500 reviews, ~365 KB payload)
    const res = http.get(`${BASE_URL}/api/reviews`, { tags: { endpoint: 'reviews_feed' } });
    reviewsFeedTrend.add(res.timings.duration);
    check(res, {
      'reviews_feed status 200': (r) => r.status === 200,
    });
  } else if (roll < 0.35) {
    // 20%: Category filter
    const res = http.get(`${BASE_URL}/api/reviews?category=electronics`, { tags: { endpoint: 'reviews_category' } });
    reviewsCategoryTrend.add(res.timings.duration);
    check(res, {
      'reviews_category status 200': (r) => r.status === 200,
    });
  } else if (roll < 0.55) {
    // 20%: Text search
    const res = http.get(`${BASE_URL}/api/reviews?search=iphone`, { tags: { endpoint: 'reviews_search' } });
    reviewsSearchTrend.add(res.timings.duration);
    check(res, {
      'reviews_search status 200': (r) => r.status === 200,
    });
  } else if (roll < 0.75) {
    // 20%: Single review detail
    const res = http.get(`${BASE_URL}/api/reviews/69faa8b1993d8388667f3c2e`, { tags: { endpoint: 'review_detail' } });
    reviewDetailTrend.add(res.timings.duration);
    check(res, {
      'review_detail status 200': (r) => r.status === 200,
    });
  } else if (roll < 0.90) {
    // 15%: Authenticated user lookup
    const res = http.get(`${BASE_URL}/api/auth/me`, { headers, tags: { endpoint: 'auth_me' } });
    authMeTrend.add(res.timings.duration);
    check(res, {
      'auth_me status 200': (r) => r.status === 200,
    });
  } else {
    // 10%: Public user profile lookup
    const res = http.get(`${BASE_URL}/api/auth/user/sourish`, { tags: { endpoint: 'user_profile' } });
    userProfileTrend.add(res.timings.duration);
    check(res, {
      'user_profile status 200': (r) => r.status === 200,
    });
  }

  sleep(0.05);
}

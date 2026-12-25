import http from 'k6/http';
import { check, sleep } from 'k6';

export const options = {
  vus: 5,
  duration: '10s',
  maxRedirects: 0,
  thresholds: { checks: ['rate==1'], http_req_duration: ['p(95)<250'] },
};

const port = __ENV.HEALTH_PORT || '8080';
if (!/^\d{1,5}$/.test(port) || Number(port) < 1 || Number(port) > 65535) {
  throw new Error('Invalid HEALTH_PORT');
}
const base = 'http://127.0.0.1:' + port;

export default function () {
  check(http.get(base + '/healthz'), { live: r => r.status === 200 });
  check(http.get(base + '/readyz'), { ready: r => r.status === 200 && r.json('ready') === true });
  check(http.get(base + '/metrics'), { metrics: r => r.status === 200 && r.body.includes('ethold_heap_alloc_bytes ') });
  sleep(0.2);
}

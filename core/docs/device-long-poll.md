# Station job polling

Authenticated clients may request `GET /device/v1/jobs?wait_ms=10000`. Without
the parameter, or with zero, the endpoint responds immediately as before.
Allowed wait: 0–10000 milliseconds. An empty timeout is a successful response
with `{"jobs":[]}`. Disconnecting releases the wait. Only one pending wait per
authenticated device is accepted; a duplicate receives 429 with Retry-After.
The `X-YaGPT-Long-Poll: 1` response header advertises support; clients should
retain their original polling interval on older servers. Jobs remain
redeliverable until acknowledged; expiry and busy backoff still apply.

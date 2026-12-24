# Secondary station registry (opt-in)

The pre-existing primary device.json is read as before. Its identity, credential, provider, household alarms and enrollment file do not change. No automatic credential creation or file migration occurs. A missing registry is empty. A malformed, oversized, symlinked or non-private registry fails closed. Startup should fail rather than enabling a fallback listener.

## Server wiring

1. After loading core.device, call openDeviceRegistry(filepath.Join(dataDir,"device-registry.json"),s). Retain the returned *deviceRegistry on core; treat error as fatal.
2. On the admin-only mux call registry.registerAdmin(mux). Keep existing loopback admin bind and bearer authentication. Do not mount this mux on LAN.
3. On the existing TLS-only listener wrap the primary handler as registry.handler(s.device.handler(s,admin)). Keep the existing primary requirement and TLS configuration. If registry support is not configured, do not enable new routes. GET /v1/devices remains backward-compatible and describes the primary. GET /v1/device-registry is the opt-in aggregate list.
4. Integration does not require reissuing credentials, restarting the station or changing its settings.

## Admin lifecycle

* GET /v1/device-registry returns public status: IDs, roles, online, revocation and latest bounded numeric telemetry. No token, digest, admin configuration, user text or audio is returned.
* POST /v1/device-registry takes id and token_sha256. Separately provision a randomly generated 32-byte token represented as 64 lowercase hex characters on the additional station using a private channel. Supply the lowercase SHA-256 hex digest of the 64 ASCII characters (not of decoded binary, no newline). Never use passwords or paste the token into chat or logs. Actual credential issuance is not performed by this module.
* DELETE /v1/device-registry/{id} revokes an additional station durably. To replace it, provision a fresh ID and token. At most 15 secondary records including tombstones. Revoked IDs and token digests cannot be reused, so old queued jobs cannot become accessible to a replacement device. Primary changes remain in the existing path.
* Atomic local writes, permission 0600. The containing directory must remain trusted and writable only by the instance owner. Restore registry backups carefully: rolling back to a snapshot taken before revocation can re-enable credentials.

## Secondary permissions

Each device must supply exactly one X-Device-ID and Authorization: Bearer header. A valid ID paired with the wrong credential is rejected. Only GET/POST /device/v1/heartbeat and per-device jobs GET and ACK are accepted on a secondary credential. A job ID alone never authorizes an ACK. Existing admin job creation primarily targets the primary; enabling explicit secondary targeting requires a separate targeted dispatch change and tests. The shared organizer, media library, session-free chat/commands, microphone, raw assistant turn and alarm endpoints are not exposed to secondary devices. Do not enable them simply by reusing the primary admin proxy; state must be partitioned by owner first.

No secondary station was enrolled or contacted during development. Offline tests use deterministic fixture strings.

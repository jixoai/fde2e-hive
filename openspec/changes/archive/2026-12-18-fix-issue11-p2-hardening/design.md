# Issue #11 P2 hardening design

## Request and identity lifecycle

1. `service use` sends an optional caller-provided idempotency key. Hive derives a keyed fingerprint from the request content and stores that fingerprint with the job. The database unique index scopes the key to the account and caller device.
2. A retry with the same key and request returns the existing job. An identical upload transfer is returned only while that upload is still incomplete. A completed upload is never reopened.
3. `service fetch` accepts an optional `Idempotency-Key`. Hive returns the same still-open transfer for a retry. Once a transfer is complete or failed, a later explicit request may create a new transfer.
4. Request budgets are keyed by account and device, bounded in memory, and return `429` with `Retry-After` when exhausted.
5. Device secrets expire after 90 days. Before sending a rotate request, the CLI writes a random idempotency key to its private device file. Hive derives the same 256-bit credential from the Hive auth secret, device ID and key, and stores only its hash and the key hash. Replaying the key returns the same credential without another audit event. A different key is rejected during the one-hour overlap, preventing concurrent responses from replacing one another in local storage.
6. Rotation makes the new secret active immediately and retains the previous hash for one hour. Provider WebSockets record the credential hash they authenticated with and stop renewing leases when that credential expires or the device is revoked.

## Transfer and device concurrency

Device rows are acquired in sorted order before service or job rows. A provider connection is inserted into the in-memory hub while a database shared lock protects its device row. Revocation takes an exclusive device lock, marks related service/job state terminal, commits, then closes registered provider and transfer connections. Transfer admission, pair registration, completion, and authorization recheck the device and service rows so revocation cannot leave a usable transfer.

TURN relay wrappers use a registration barrier. Revocation can discover and close a wrapper as soon as it is tracked, while the wrapper's idempotent unregister callback is being installed. Closing waits for that callback installation, preventing both the data race and stale allocation entries.

P2P recovery statuses are limited to recognized signaling/peer failures. A valid retry may reuse the transfer ID through WebSocket relay. Integrity failures, authorization loss, expiry, and revocation remain terminal. An in-progress P2P pair that observes its own recoverable failure exits without converting that retryable failure into a failed job.

## Retention and worker bounds

The server maintenance loop marks at most 100 expired unfinished jobs per database batch and deletes at most 100 finished jobs per batch after seven further days. Each sweep runs at startup and once per minute, with a 30-second budget and at most ten batches per phase. Cascading foreign keys remove related transfers.

The provider CLI runs a fixed pool for jobs and a separate fixed pool for downloads. Event queues and lease tokens have explicit limits. Downloads left incomplete are claimed in batches by periodic database polling. The CLI scans its private task directory in batches and removes recognized job artifacts older than fourteen days. Symlinks are removed as links and are never followed.

## Local commands and Android lineage

Command services record a canonical working directory when registered. At execution, the directory is checked again for symlink components and directory type before assigning it to the process working directory. Service event job, service, and transfer identifiers are validated before they are used in filesystem paths.

Command input format detection recognizes `.tar`, matching the server and provider format allow-list. Android APK verification captures bounded stdout and stderr from `apksigner verify --print-certs`. The active Hive key fingerprint must appear among the output signers. Additional signers are accepted only when they belong to the registered lineage. Historical Android keys are checked for ownership and revocation but may be past certificate expiry. Active signing keys remain subject to certificate validity checks.

## Database migration and CI

Migration `0033` adds credential expiry and overlap columns, job/fetch idempotency data, retention indexes, composite transfer scope keys, active fingerprint uniqueness, and triggers for provider-owned unique lineage references. Existing duplicate active fingerprints are revoked and any referencing services are disabled before the unique index is created.

The GitHub-hosted workflow runs all server tests against PostgreSQL 18, all Web tests and workspace type checks, CLI tests, OpenAPI drift, parity checks, and cross-compilation. The separate pre-existing `pnpm-lock.yaml` change is not part of this implementation commit.

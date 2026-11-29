# AegisVM — Day 1 Engineering Review

**Date:** 2026-11-29
**Milestone:** Foundation, VM Creation API, Idempotency, Durable Job Persistence

## 1. Day 1 Objective

Establish the engineering foundation for AegisVM: a Go-based microVM orchestration control plane with PostgreSQL as its source of truth.

The first milestone focuses on a reliable VM creation request path and durable job infrastructure. The project uses a single-host simulator as its initial execution target, while keeping the architecture extensible toward multi-host scheduling and a real microVM runtime.

## 2. What Was Implemented

### Repository and architecture foundation
- Defined project requirements, architecture, VM lifecycle, and data model.
- Recorded architecture decisions for the modular monolith, PostgreSQL source of truth, and single-host simulator.
- Established Go module and backend package structure.
- Added PostgreSQL development infrastructure using Docker Compose.

### VM domain and application layer
- Implemented the VM domain model.
- Defined explicit VM lifecycle states and permitted transitions.
- Added validation for VM identity, tenant identity, CPU, and memory.
- Implemented the VM creation application use case.
- Generated VM and operation identifiers within the application layer.

### HTTP API
- Added a Chi-based HTTP API.
- Implemented health and readiness endpoints.
- Implemented `POST /v1/vms`.
- Added request validation, strict JSON decoding, request-size limits, and structured HTTP error mapping.
- Required an `Idempotency-Key` for VM creation.
- Returned HTTP 202 Accepted when a creation request is durably accepted.

### Idempotency and PostgreSQL persistence
- Added deterministic request fingerprinting.
- Implemented transactional VM creation, operation persistence, and idempotency-key persistence.
- Added handling for repeated requests and conflicting payloads.
- Added recovery logic for uncertain database commit outcomes.
- Added a durable provisioning job to the same transaction as VM and operation creation.

### Durable job infrastructure
- Added the jobs database migration.
- Added job types, validation, and a repository contract.
- Implemented PostgreSQL job claiming with `FOR UPDATE SKIP LOCKED`.
- Implemented worker leases and lease renewal.
- Implemented expired-lease reclamation.
- Implemented job completion, retry, and permanent failure.
- Updated associated operation status transactionally with job lifecycle changes.
- Added attempt limits, lease consistency constraints, and queue indexes.

## 3. Important Architecture Decisions

### PostgreSQL is the source of truth
VM creation, operations, idempotency records, and provisioning jobs are persisted transactionally.

This prevents a request from creating a VM record without its corresponding durable provisioning job.

### Durable queue instead of in-memory jobs
The initial queue is database-backed. A process restart does not erase pending jobs.

Workers can claim jobs using row locking and `SKIP LOCKED`, allowing concurrent workers to claim different jobs without claiming the same eligible row.

### Leases instead of permanent ownership
A worker's claim has an expiry time and a unique lease token. Expired jobs can be reclaimed by another worker.

A stale worker cannot renew, complete, retry, or fail a job using an expired or superseded lease.

### At-least-once execution
The queue is designed for at-least-once job execution. It does not promise exactly-once message delivery.

Business-level idempotency and transactional database operations are required to make retries safe.

### Modular monolith
The API, application logic, domain, and infrastructure adapters remain within one Go codebase, with explicit boundaries.

This avoids premature distributed-service complexity while preserving the ability to split independently deployable components later.

## 4. Verification Performed

The following checks passed:

| Verification | Result |
|---|---|
| `go test ./...` | Passed |
| `go test -race ./...` | Passed |
| `go vet ./...` | Passed |
| PostgreSQL repository integration tests | Passed |
| PostgreSQL integration tests with race detector | Passed |
| `git diff --cached --check` | Passed |

PostgreSQL integration coverage includes:
- VM creation idempotency.
- Transaction rollback.
- Concurrent idempotency requests.
- Recovery from uncertain commit outcomes.
- Job claim and lease renewal.
- Expired-lease reclamation.
- Retry and attempt exhaustion.
- Permanent job failure.
- Concurrent job claiming.

Database integration tests are opt-in using `AEGISVM_INTEGRATION_TESTS=1` and require the PostgreSQL environment variables.

## 5. Current API and Job Semantics

`POST /v1/vms` accepts a validated request and requires an idempotency key.

A successful response indicates that the request and its durable provisioning job have been accepted and persisted.

HTTP 202 does **not** mean that a VM is already running.

The job repository currently supports the persistence and lifecycle mechanics needed by a worker. The worker execution process has not yet been implemented.

## 6. Not Yet Implemented

The following are intentionally left for subsequent milestones:

- Independent worker executable and worker polling loop.
- Runtime adapter and VM provisioning simulator.
- Compute scheduling and transactional resource reservations.
- Network creation, IP allocation, virtual interfaces, and firewall policy.
- Reconciliation and recovery loop.
- Billing ledger and idempotent billing processing.
- Prometheus metrics and Grafana dashboards.
- Load, stress, and chaos testing.
- CI workflow and deployment hardening.
- Real Firecracker integration on a Linux/KVM host.

The current implementation does not launch actual microVMs and does not enforce real network packet filtering.

## 7. Known Follow-up Work

- Add focused tests for any uncovered job repository edge cases.
- Implement the worker process and connect it to the durable job repository.
- Add a runtime abstraction and deterministic simulator.
- Implement compute reservation and provisioning orchestration.
- Add reconciliation for jobs and runtime state.
- Continue reviewing transaction boundaries, lease behavior, and failure recovery as the workflow grows.

## 8. Day 1 Assessment

The foundation now supports a durable VM creation request path:

1. The API validates the request.
2. The application layer creates the VM and operation identities.
3. The repository persists the VM, operation, idempotency record, and provisioning job in one transaction.
4. A repeated request with the same key can recover the original result.
5. A worker can later claim the durable job using a lease.
6. Job completion, retry, and failure can update persistent operation state.

**Day 1 outcome:** The request and persistence foundation is implemented and verified. The next milestone is to execute these durable jobs through a worker and a simulated runtime.

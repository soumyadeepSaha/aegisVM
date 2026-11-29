
# AegisVM — System Requirements

## 1. Overview

AegisVM is a fault-tolerant microVM orchestration control plane
built in Go.

It manages logical compute instances through scheduling,
resource allocation, networking, provisioning, billing and
failure recovery.

The initial implementation uses a runtime simulator. Actual
Firecracker execution and host-level network isolation are
future integration goals.

## 2. Functional Requirements

### FR-01: VM Lifecycle Management

The system must:
- Create and retrieve VM instances.
- Support start, stop and terminate operations.
- Enforce valid lifecycle transitions.
- Persist lifecycle state in PostgreSQL.
- Reject invalid state transitions.

### FR-02: Resource Scheduling

The scheduler must:
- Track available CPU and memory capacity.
- Reserve resources before provisioning.
- Prevent concurrent requests from over-allocating capacity.
- Release reservations when instances terminate.
- Persist resource allocation records.

### FR-03: Durable Job Processing

The worker system must:
- Process asynchronous provisioning operations.
- Persist jobs before acknowledging successful submission.
- Support retries and exponential backoff.
- Recover jobs after worker crashes.
- Prevent two workers from simultaneously owning the
  same active job.

### FR-04: Network Management

The network subsystem must:
- Allocate unique IP addresses.
- Associate virtual NICs with VMs.
- Support inbound and outbound firewall policies.
- Support network-level and VM-level rules.
- Default to deny unless explicitly permitted.
- Enforce tenant isolation in policy evaluation.

Initial implementation uses simulated networking.

### FR-05: Billing and Idempotency

The billing subsystem must:
- Record immutable billing events.
- Reject duplicate event identifiers.
- Handle concurrent retries safely.
- Use database transactions for ledger and balance updates.
- Avoid floating-point monetary calculations.

The objective is exactly-once business effects, not exactly-once
message delivery.

### FR-06: Recovery and Reconciliation

The recovery subsystem must:
- Detect stale provisioning jobs.
- Detect mismatches between database and runtime state.
- Recover eligible interrupted operations.
- Clean up orphaned simulated resources.
- Record recovery attempts and failures.

## 3. Non-Functional Requirements

### Reliability
- Durable operations must survive API and worker restarts.
- Failed operations must have observable terminal states.
- Retries must not duplicate business effects.

### Consistency
- Resource allocation must be concurrency-safe.
- VM state transitions must be validated.
- Billing ledger writes must be transactionally consistent.

### Scalability
- Target: 100 concurrent logical VMs in the simulator.
- Support independently running API and worker processes.
- Use bounded worker concurrency.

### Observability
- Structured application logs.
- Prometheus metrics.
- Grafana dashboards.
- Job retry and failure visibility.

### Maintainability
- Clear domain and infrastructure boundaries.
- Runtime and network adapters.
- Automated tests.
- Architecture Decision Records (ADRs).

## 4. Initial Acceptance Criteria

| ID | Acceptance criterion |
|---|---|
| AC-01 | Create and retrieve a VM through the API |
| AC-02 | Invalid lifecycle transitions are rejected |
| AC-03 | Concurrent allocation never exceeds configured capacity |
| AC-04 | Jobs survive worker restarts |
| AC-05 | Duplicate billing events produce one ledger effect |
| AC-06 | IP allocation prevents duplicate assignments |
| AC-07 | Firewall policy evaluation follows default-deny |
| AC-08 | Reconciliation detects simulated runtime mismatches |
| AC-09 | 100 logical VMs can be exercised in load tests |
| AC-10 | Metrics expose provisioning and worker failures |

These are targets to verify through tests, not claims about
existing functionality.

## 5. Out of Scope for Initial Implementation

- Production Firecracker execution.
- Actual hardware virtualization.
- Real Linux packet filtering and TAP configuration.
- Multi-region deployment.
- Kubernetes orchestration.
- Production payment gateway integration.
- Production multi-tenant security certification.

## 6. Technology Decisions Under Consideration

- Language: Go
- HTTP: Chi
- Database: PostgreSQL
- Database access: pgx and explicit SQL
- Migrations: Goose
- Local infrastructure: Docker Compose
- Metrics: Prometheus
- Dashboards: Grafana
- Load testing: k6
- CI: GitHub Actions


# AegisVM — System Architecture

## 1. Architectural Vision

AegisVM is an extensible VM orchestration control plane
responsible for provisioning, scheduling, networking,
resource management, lifecycle operations and recovery.

The system follows a modular monolith architecture with
independently executable API and worker processes.

The initial implementation uses a logical runtime simulator.
The architecture must support future integration with
Firecracker and other runtime providers.

## 2. Architectural Principles

1. Domain logic must not depend on infrastructure frameworks.
2. PostgreSQL is the source of truth for persistent state.
3. Long-running operations must execute asynchronously.
4. Infrastructure operations must support idempotency
   or compensating actions.
5. Resource allocation must be concurrency-safe.
6. Runtime and network implementations must be replaceable.
7. Every subsystem must have explicit responsibilities.
8. Failures must be observable and recoverable.

## 3. Major Components

### 3.1 API Layer

Responsibilities:
- Accept client requests.
- Validate HTTP input.
- Authenticate and authorize requests as implemented.
- Invoke application services.
- Return consistent HTTP responses.

Initial technology: Go and Chi.

### 3.2 Application Layer

Coordinates business workflows.

Services:
- VM lifecycle service
- Scheduling service
- Resource allocation service
- Network management service
- Billing service
- Recovery service

### 3.3 Domain Layer

Contains core business rules:
- VM lifecycle state machine
- Valid state transitions
- Resource capacity invariants
- Network policy rules
- Billing invariants

The domain layer must not import HTTP, database or
runtime-specific packages.

### 3.4 Persistence Layer

PostgreSQL stores:
- VM records
- Host capacity
- Resource reservations
- Network allocations
- Firewall rules
- Durable jobs
- Billing ledger entries
- Operation history

Database access will initially use pgx and explicit SQL.

### 3.5 Worker Engine

Responsibilities:
- Claim durable jobs.
- Execute provisioning operations.
- Renew job leases.
- Retry recoverable failures.
- Record terminal failures.
- Support graceful shutdown.

API and worker processes can run independently.

### 3.6 Runtime Adapter

Defines the contract for VM execution.

Initial implementation:
- Logical runtime simulator.

Future implementations:
- Firecracker runtime.
- Other compatible virtualization providers.

The application layer must not depend on a specific runtime.

### 3.7 Network Adapter

Responsibilities:
- IP allocation.
- Virtual NIC management.
- Network attachment.
- Firewall policy application.
- Network cleanup.

Initial implementation simulates network operations.
Future implementation may use Linux networking,
TAP devices, routing and host firewall configuration.

### 3.8 Observability

- Structured application logs.
- Prometheus metrics.
- Grafana dashboards.
- Job execution and retry visibility.
- VM provisioning latency and failure metrics.

## 4. VM Provisioning Workflow

1. Client submits a VM creation request.
2. API validates the request.
3. Application layer creates a durable operation.
4. PostgreSQL persists the VM and provisioning job.
5. API returns an operation identifier.
6. Worker claims the job.
7. Scheduler selects a suitable host.
8. Resource manager reserves CPU and memory.
9. Network manager allocates an IP and virtual NIC.
10. Network policies are prepared.
11. Runtime adapter creates the VM.
12. Runtime is started and verified.
13. Network configuration is verified.
14. VM state transitions to RUNNING.
15. Operation is marked successful.

Failures must trigger appropriate cleanup,
compensation or recovery workflows.

## 5. Scalability Strategy

Initial:
- One logical control plane.
- Multiple API instances can be supported.
- Multiple worker instances can process durable jobs.
- PostgreSQL coordinates persistent state and job ownership.
- Bounded worker concurrency.
- Transactional resource allocation.

Future:
- Host-aware scheduling.
- Multiple compute nodes.
- Runtime-specific placement.
- Distributed control-plane deployment.
- Broker-based job distribution if justified.

## 6. Extensibility Strategy

Subsystems will expose focused contracts where
multiple implementations are expected.

Examples:
- RuntimeProvider
- NetworkProvider
- SchedulerPolicy

We will avoid unnecessary abstractions where only
one implementation exists and no meaningful variation
is expected.

## 7. Reliability Strategy

- Durable asynchronous operations.
- Idempotency keys.
- Transactional resource reservations.
- Job leases and retry policies.
- Immutable billing ledger.
- Reconciliation loops.
- Graceful shutdown.
- Integration and concurrency testing.

## 8. Initial Limitations

The simulator does not provide actual hardware
virtualization, kernel isolation or real packet filtering.

Firecracker and Linux/KVM integration are future
implementation milestones.

These limitations must remain explicit in documentation.

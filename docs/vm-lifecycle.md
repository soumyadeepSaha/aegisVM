
# AegisVM — VM Lifecycle Design

## 1. Purpose

Define the lifecycle of a VM managed by AegisVM.

The lifecycle state machine is responsible for enforcing
legal transitions and preventing inconsistent VM states.

## 2. VM States

- REQUESTED
- SCHEDULING
- PROVISIONING
- RUNNING
- STOPPING
- STOPPED
- STARTING
- TERMINATING
- TERMINATED
- FAILED

## 3. Allowed Transitions

| From | To |
|---|---|
| REQUESTED | SCHEDULING |
| SCHEDULING | PROVISIONING |
| SCHEDULING | FAILED |
| PROVISIONING | RUNNING |
| PROVISIONING | FAILED |
| RUNNING | STOPPING |
| RUNNING | TERMINATING |
| STOPPING | STOPPED |
| STOPPING | FAILED |
| STOPPED | STARTING |
| STOPPED | TERMINATING |
| STARTING | RUNNING |
| STARTING | FAILED |
| FAILED | SCHEDULING |
| FAILED | TERMINATING |
| TERMINATING | TERMINATED |

TERMINATED is a terminal state.

Retry from FAILED requires an explicit operation and
verification of previous resource cleanup.

## 4. Separate State Models

### VM State

Represents the control plane's persisted lifecycle state.

### Operation State

Represents an individual client-requested operation,
such as create, start, stop or terminate.

### Job State

Represents background execution:

- PENDING
- RUNNING
- RETRY_WAIT
- SUCCEEDED
- DEAD

### Runtime State

Represents the state observed from the runtime provider.

These states must not be treated as interchangeable.

## 5. Concurrency Control

Each VM record will contain a monotonically increasing
version number.

Lifecycle updates use conditional database updates
based on the expected state and version.

A failed conditional update indicates a concurrent
modification or invalid transition.

## 6. Failure Handling

- Transient failures may be retried.
- Permanent failures transition the VM to FAILED.
- Cleanup operations must be safe to retry.
- Interrupted operations must be discoverable.
- Reconciliation compares persisted and observed runtime state.
- Termination must not be reported successful until
  required cleanup is verified.

## 7. Worker Recovery

A worker claims jobs using database-backed leases.

If a worker crashes:
1. Its lease eventually expires.
2. Another worker can reclaim the job.
3. The new worker inspects persisted operation state.
4. Runtime state is inspected before repeating side effects.
5. The operation resumes or performs compensation.

## 8. Important Invariants

1. TERMINATED VMs cannot transition to another state.
2. Only valid transitions are accepted.
3. A VM cannot have conflicting active lifecycle operations.
4. Resource reservations cannot be duplicated.
5. Retried provisioning must not create duplicate runtime instances.
6. State updates must be concurrency-safe.
7. Every lifecycle operation must be auditable.

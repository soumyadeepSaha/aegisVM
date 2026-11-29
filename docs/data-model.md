
# AegisVM — Database and Data Model Design

## 1. Database Strategy

PostgreSQL is the authoritative source of truth for
VM lifecycle, compute allocation, operations, jobs,
networking and billing.

The initial implementation uses a single logical compute
host. The schema supports multiple hosts without requiring
a redesign of the VM ownership model.

Database access uses pgx and explicit SQL.

## 2. Core Entities

### 2.1 tenants

Represents a customer or ownership boundary.

Important fields:
- id
- name
- status
- created_at
- updated_at

### 2.2 hosts

Represents a logical compute host.

Important fields:
- id
- name
- status
- total_vcpu
- total_memory_mib
- allocated_vcpu
- allocated_memory_mib
- created_at
- updated_at

The initial environment seeds one active host.

Capacity counters are maintained transactionally with
resource reservations. Reconciliation will detect drift.

### 2.3 virtual_machines

Represents a managed VM.

Important fields:
- id
- tenant_id
- host_id (nullable until scheduled)
- name
- state
- vcpu
- memory_mib
- version
- created_at
- updated_at

The version field supports optimistic concurrency control.

### 2.4 resource_reservations

Tracks compute resources reserved for VMs.

Important fields:
- id
- vm_id
- host_id
- vcpu
- memory_mib
- status
- created_at
- released_at

Only one active reservation is allowed per VM.

Reservation creation and host capacity updates must occur
within the same database transaction.

### 2.5 runtime_instances

Maps a logical VM to a runtime-provider instance.

Important fields:
- id
- vm_id
- provider
- provider_instance_id
- observed_state
- last_observed_at
- created_at
- updated_at

Provider identity must not leak into domain logic.

### 2.6 operations

Represents a logical user-requested action.

Important fields:
- id
- tenant_id
- vm_id
- operation_type
- status
- idempotency_key
- created_at
- completed_at

An operation is distinct from its execution attempts.

### 2.7 jobs

Represents durable asynchronous work.

Important fields:
- id
- operation_id
- job_type
- status
- payload
- attempts
- max_attempts
- run_at
- lease_owner
- lease_expires_at
- created_at
- updated_at

A job may be retried multiple times.

Workers claim jobs atomically using PostgreSQL
FOR UPDATE SKIP LOCKED and database-backed leases.

### 2.8 job_attempts

Stores execution history.

Important fields:
- id
- job_id
- attempt_number
- worker_id
- status
- error_message
- started_at
- completed_at

This table supports debugging and recovery analysis.

## 3. Networking Entities

### 3.1 networks

Represents a tenant-owned virtual network.

Important fields:
- id
- tenant_id
- name
- cidr
- status
- created_at

### 3.2 network_interfaces

Represents a virtual NIC attached to a VM.

Important fields:
- id
- vm_id
- network_id
- mac_address
- status
- created_at

### 3.3 network_allocations

Tracks allocated IP addresses.

Important fields:
- id
- network_id
- vm_id
- ip_address
- status
- allocated_at
- released_at

Active IP assignments must be unique within a network.

### 3.4 firewall_rules

Represents network security policies.

Important fields:
- id
- network_id (nullable)
- vm_id (nullable)
- direction
- action
- protocol
- port_start
- port_end
- cidr
- priority
- enabled
- created_at

A rule must belong to exactly one scope:
a network or an individual VM.

The default policy is deny unless explicitly permitted.

## 4. Billing Entities

### 4.1 billing_accounts

Important fields:
- id
- tenant_id
- balance_minor
- currency
- updated_at

Monetary amounts use integer minor units.

### 4.2 billing_ledger

Immutable record of billing events.

Important fields:
- id
- account_id
- event_id
- event_type
- amount_minor
- currency
- vm_id
- created_at

event_id has a UNIQUE constraint.

Ledger insertion and account balance updates occur
within the same transaction.

## 5. Idempotency

### idempotency_keys

Important fields:
- id
- tenant_id
- key
- request_hash
- operation_id
- created_at
- expires_at

A tenant cannot reuse an idempotency key for a different
request payload.

Repeated requests with the same key and request hash
must return the original operation.

## 6. Relationships

- One tenant owns many VMs.
- One host can run many VMs.
- One VM can have historical resource reservations.
- One VM can have runtime-instance records.
- One VM can have multiple lifecycle operations.
- One operation owns one primary durable job initially.
- One job can have multiple execution attempts.
- One tenant can own multiple networks.
- One network can contain multiple interfaces and allocations.
- One network or VM can have firewall rules.
- One tenant has a billing account.
- One billing account has multiple ledger entries.

## 7. Transactional Invariants

### Resource Allocation

1. Lock or conditionally update host capacity.
2. Verify sufficient CPU and memory.
3. Update allocated capacity.
4. Insert resource reservation.
5. Commit both changes atomically.

### Billing

1. Insert a ledger event with a unique event ID.
2. Update the account balance.
3. Commit both changes atomically.

A duplicate event must not produce another balance update.

### VM Lifecycle

Updates must check the expected current state and version.

Concurrent stale updates must not silently overwrite
newer lifecycle state.

### Job Execution

Jobs are claimed atomically.

A worker must own a valid lease before processing a job.
Expired leases make eligible jobs available for recovery.

## 8. Initial Deployment Scope

The first database migration will introduce only the
tables required for the initial VM provisioning workflow.

Additional networking, billing and audit tables will
be introduced in later milestones.

The data model is designed for future multi-host
scheduling while the initial implementation uses
one seeded logical host.

## 9. Additional Integrity Constraints

### 9.1 Resource Reservation Integrity

- CPU and memory requests must be positive.
- Allocated host capacity must never exceed total capacity.
- Allocated capacity must never become negative.
- Only one active reservation may exist per VM.
- Reservation creation and host capacity updates must
  occur in the same database transaction.
- Released reservations must not be released twice.

Resource reservation records are the authoritative
allocation history. Host allocation counters are
transactionally maintained capacity summaries.

### 9.2 Runtime Identity

- A provider instance identifier must be unique
  within its provider.
- A VM must not have multiple active runtime instances.
- Runtime creation must use a stable operation or
  VM identity as its idempotency reference.
- Runtime state must be reconciled with persisted state.

### 9.3 Network Integrity

- An IP address must be unique among active allocations
  within the same network.
- Released IP addresses may be allocated again.
- A VM interface must belong to a valid network.
- Network CIDRs must be validated before creation.
- Tenant ownership must be checked before attaching
  a VM to a network.
- Firewall rules must belong to exactly one scope:
  a network or an individual VM.

### 9.4 Operation and Job Integrity

- Operations represent logical client requests.
- Jobs represent executable work.
- Job attempts represent individual execution attempts.
- Retrying a job must not create a duplicate operation.
- Job claiming and lease ownership must be atomic.
- Expired leases must make eligible jobs recoverable.
- A stale worker must not overwrite the result of a
  newer worker's successful execution.

### 9.5 Idempotency Integrity

- Idempotency keys are unique per tenant.
- The same key and request hash return the original operation.
- The same key with a different request hash is rejected.
- Idempotency records must be retained for a documented
  period sufficient to cover supported client retries.

### 9.6 Billing Integrity

- Ledger entries are append-only.
- Event identifiers are unique.
- Account balance updates and ledger insertion share
  one database transaction.
- Monetary amounts use integer minor units.
- Duplicate event processing must not update the
  account balance again.

### 9.7 Tenant Isolation

Every tenant-owned resource must be checked against
the requesting tenant.

Application authorization must not rely only on
unguessable resource identifiers.

Database foreign keys and ownership constraints
must preserve valid relationships.

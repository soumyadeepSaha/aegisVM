
# ADR-002: PostgreSQL as the Source of Truth

## Status

Accepted

## Context

AegisVM manages stateful and asynchronous workflows.

These workflows require:
- Durable VM lifecycle state.
- Transactional resource allocation.
- Concurrent job claiming.
- Idempotent request processing.
- Immutable billing records.
- Recovery after worker failures.

The system needs a reliable persistence layer that
supports transactions, constraints and concurrency control.

## Decision

Use PostgreSQL as the authoritative source of truth.

All critical control-plane state will be persisted in
PostgreSQL.

The initial durable job queue will also use PostgreSQL.

Workers will claim jobs using transactions and
SELECT FOR UPDATE SKIP LOCKED.

Database-backed leases will coordinate job ownership.

## Alternatives Considered

### Redis

Not selected as the primary database because:
- Critical business state requires relational constraints.
- Resource allocation and billing need transactional consistency.
- Redis would introduce another persistence system.

Redis may be introduced later for caching or ephemeral
coordination if profiling justifies it.

### Kafka

Not selected as the initial job queue because:
- Adds broker deployment and operational complexity.
- Does not replace relational transactions.
- The initial workload does not justify a separate
  distributed event-streaming platform.

Kafka may be introduced later for event distribution,
analytics or independently consumed event streams.

## Consequences

Positive:
- ACID transactions.
- Strong relational constraints.
- Durable job storage.
- Atomic job claiming.
- Simplified local infrastructure.
- Easier recovery and debugging.

Trade-offs:
- Database throughput becomes an important scaling factor.
- Job polling introduces database load.
- Queue throughput must be measured under realistic workloads.

## Reliability Considerations

- Jobs are persisted before the API reports acceptance.
- Job claiming is atomic.
- Leases expire after worker failure.
- Processing is at least once.
- Business operations must be idempotent.
- Billing ledger insertion and balance updates share
  one database transaction.

Exactly-once message delivery is not assumed.

## Future Considerations

Introduce a dedicated message broker only when measured
throughput, event fan-out or independent consumer
requirements justify it.

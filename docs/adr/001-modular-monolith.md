
# ADR-001: Adopt a Modular Monolith Architecture

## Status

Accepted

## Context

AegisVM requires several interconnected subsystems:

- VM lifecycle management
- Compute scheduling
- Resource allocation
- Networking
- Billing
- Background job processing
- Recovery and reconciliation

These subsystems need clear boundaries while maintaining
transactional consistency for important operations.

Starting with independently deployed microservices would
introduce distributed transactions, service discovery,
network failures and operational complexity prematurely.

## Decision

Adopt a modular monolith architecture.

The application will have clearly separated domain,
application and infrastructure responsibilities.

The API and worker will be independently executable
processes built from the same Go codebase.

Modules will communicate through explicit application
interfaces rather than directly depending on infrastructure.

## Alternatives Considered

### Microservices

Rejected initially because:
- Adds distributed communication complexity.
- Makes transactional workflows harder.
- Requires additional deployment infrastructure.
- Increases operational overhead.

### Single-layer monolithic application

Rejected because:
- Creates tightly coupled business logic.
- Makes runtime and networking replacement difficult.
- Reduces testability and maintainability.

## Consequences

Positive:
- Clear module boundaries.
- Simpler local development.
- Easier transactional consistency.
- Independent API and worker execution.
- Future extraction of modules remains possible.

Trade-offs:
- Modules share one deployment codebase.
- Database schema ownership must be carefully managed.
- Boundaries must be enforced through code review and tests.

## Future Considerations

Extract a module into an independent service only when
there is a demonstrated scaling, deployment or ownership
requirement that justifies the additional complexity.

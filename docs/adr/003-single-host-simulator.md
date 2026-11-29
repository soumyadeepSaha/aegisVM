
# ADR-003: Single-Host Simulator with Multi-Host-Capable Architecture

## Status

Accepted

## Context

AegisVM requires compute scheduling and resource
allocation across logical compute hosts.

The initial development environment is a local Mac.
Actual Firecracker execution requires Linux/KVM and
is outside the initial local implementation.

We need to demonstrate scheduling, capacity management
and concurrent resource allocation without introducing
unnecessary distributed infrastructure.

## Decision

Implement a single logical compute host initially.

The host will be represented as a first-class database
entity with configurable CPU and memory capacity.

Every scheduled VM will reference its assigned host.

The scheduler will operate through host abstractions
rather than assuming a globally available single host.

## Initial Implementation

- Seed one active logical compute host.
- Track total and allocated CPU.
- Track total and allocated memory.
- Perform transactional resource reservations.
- Reject allocations exceeding host capacity.
- Release reservations safely during cleanup.

## Future Multi-Host Extension

The architecture must support:

- Multiple compute hosts.
- Host health and availability.
- Capacity-aware placement.
- Host selection policies.
- VM-to-host affinity constraints.
- Host failure detection.
- Reconciliation of host and runtime state.

## Alternatives Considered

### Implement Multi-Host Scheduling Immediately

Rejected initially because:
- Increases implementation and testing complexity.
- Requires additional host failure scenarios.
- Distracts from core lifecycle and reliability guarantees.

### Hardcode a Single Host in Application Logic

Rejected because:
- Couples scheduling to one host.
- Makes future multi-host support difficult.
- Prevents realistic host-aware placement tests.

## Consequences

Positive:
- Manageable initial implementation.
- Real resource scheduling and reservation logic.
- Multi-host-compatible data model.
- Clear future extension path.

Trade-offs:
- Initial load tests measure logical VM concurrency,
  not distributed physical compute capacity.
- Host failure testing initially uses simulation.

## Important Limitation

The initial simulator does not execute real virtual
machines or provide hardware-level isolation.

A real runtime integration requires a compatible
Linux/KVM environment and a runtime provider such
as Firecracker.

## Future Considerations

Introduce multiple logical hosts and placement policies
after the initial single-host provisioning workflow,
resource allocation and recovery mechanisms are tested.

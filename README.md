
# AegisVM

**Provision. Isolate. Recover. Scale.**

AegisVM is a fault-tolerant microVM orchestration control plane
built with Go. It explores the engineering challenges behind
provisioning, scheduling, networking, resource allocation,
billing, and recovery in a virtualized compute platform.

## Project Vision

Build a reliable orchestration platform that manages the
lifecycle of isolated compute instances through a durable,
observable, and extensible backend.

## Core Capabilities

- VM lifecycle management
- Resource-aware scheduling
- Durable asynchronous job processing
- Idempotent operations and billing
- Network isolation and IP allocation
- Firewall policy management
- Failure recovery and reconciliation
- Metrics and operational observability

## Technology Stack

- Go
- PostgreSQL
- Docker and Docker Compose
- Prometheus and Grafana
- GitHub Actions
- k6

## Architecture

The initial implementation uses a modular monolith with
separate API and worker processes.

PostgreSQL acts as the source of truth. Runtime and networking
are isolated behind adapters so that a simulator can be used
during local development and a real virtualization backend
can be introduced later.

## Development Status

Currently in the initial engineering and architecture phase.

## Important Scope Note

The initial runtime is a logical simulator. It does not
represent actual Firecracker microVM execution or real
hardware-level network isolation.

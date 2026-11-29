-- +goose Up

CREATE TABLE hosts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE CHECK (length(trim(name)) > 0),
    total_cpu INTEGER NOT NULL CHECK (total_cpu > 0),
    total_memory_mb BIGINT NOT NULL CHECK (total_memory_mb > 0),
    allocated_cpu INTEGER NOT NULL DEFAULT 0 CHECK (allocated_cpu >= 0),
    allocated_memory_mb BIGINT NOT NULL DEFAULT 0 CHECK (allocated_memory_mb >= 0),
    status TEXT NOT NULL DEFAULT 'ACTIVE'
        CHECK (status IN ('ACTIVE', 'DRAINING', 'OFFLINE')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT hosts_cpu_capacity_check
        CHECK (allocated_cpu <= total_cpu),

    CONSTRAINT hosts_memory_capacity_check
        CHECK (allocated_memory_mb <= total_memory_mb)
);

-- +goose Down

DROP TABLE hosts;

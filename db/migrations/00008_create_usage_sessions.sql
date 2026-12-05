-- +goose Up

CREATE TABLE usage_sessions (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,

    tenant_id TEXT NOT NULL,
    vm_id TEXT NOT NULL,

    opened_by_operation_id TEXT NOT NULL,
    closed_by_operation_id TEXT,

    cpu INTEGER NOT NULL CHECK (cpu > 0),
    memory_mb BIGINT NOT NULL CHECK (memory_mb > 0),

    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT usage_sessions_tenant_vm_fk
        FOREIGN KEY (tenant_id, vm_id)
        REFERENCES virtual_machines(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT usage_sessions_open_operation_fk
        FOREIGN KEY (tenant_id, opened_by_operation_id)
        REFERENCES operations(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT usage_sessions_close_operation_fk
        FOREIGN KEY (tenant_id, closed_by_operation_id)
        REFERENCES operations(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT usage_sessions_end_time_check
        CHECK (ended_at IS NULL OR ended_at >= started_at),
    
    CONSTRAINT usage_sessions_closure_consistency_check
    CHECK (
        (ended_at IS NULL AND closed_by_operation_id IS NULL)
        OR
        (ended_at IS NOT NULL AND closed_by_operation_id IS NOT NULL)
    ),
    
    CONSTRAINT usage_sessions_open_operation_unique
        UNIQUE (tenant_id, opened_by_operation_id)
);

-- A VM can have only one open usage session at a time.
CREATE UNIQUE INDEX idx_usage_sessions_one_open_per_vm
    ON usage_sessions(tenant_id, vm_id)
    WHERE ended_at IS NULL;

-- Efficiently retrieve historical usage for a tenant.
CREATE INDEX idx_usage_sessions_tenant_started
    ON usage_sessions(tenant_id, started_at DESC);

-- +goose Down

DROP TABLE usage_sessions;

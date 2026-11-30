
-- +goose Up

CREATE TABLE runtime_instances (
    id TEXT PRIMARY KEY,

    tenant_id TEXT NOT NULL,
    vm_id TEXT NOT NULL,
    host_id TEXT,

    runtime_id TEXT NOT NULL,
    runtime_type TEXT NOT NULL
        CHECK (runtime_type IN ('SIMULATOR', 'FIRECRACKER')),

    state TEXT NOT NULL
        CHECK (state IN (
            'CREATED',
            'RUNNING',
            'STOPPED',
            'TERMINATED',
            'FAILED'
        )),

    last_seen_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT runtime_instances_tenant_vm_fk
        FOREIGN KEY (tenant_id, vm_id)
        REFERENCES virtual_machines(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT runtime_instances_host_fk
        FOREIGN KEY (host_id)
        REFERENCES hosts(id)
        ON DELETE RESTRICT,

    CONSTRAINT runtime_instances_tenant_vm_unique
        UNIQUE (tenant_id, vm_id),

    CONSTRAINT runtime_instances_runtime_id_unique
        UNIQUE (runtime_type, runtime_id)
);

CREATE INDEX idx_runtime_instances_host_id
    ON runtime_instances(host_id);

CREATE INDEX idx_runtime_instances_state
    ON runtime_instances(state);

CREATE INDEX idx_runtime_instances_last_seen
    ON runtime_instances(last_seen_at);

-- +goose Down

DROP TABLE runtime_instances;

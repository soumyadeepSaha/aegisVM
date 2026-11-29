

-- +goose Up

CREATE TABLE virtual_machines (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL
        REFERENCES tenants(id) ON DELETE RESTRICT,
    host_id TEXT
        REFERENCES hosts(id) ON DELETE RESTRICT,
    cpu INTEGER NOT NULL CHECK (cpu > 0),
    memory_mb BIGINT NOT NULL CHECK (memory_mb > 0),
    state TEXT NOT NULL DEFAULT 'REQUESTED'
        CHECK (state IN (
            'REQUESTED',
            'SCHEDULING',
            'PROVISIONING',
            'RUNNING',
            'STOPPING',
            'STOPPED',
            'STARTING',
            'TERMINATING',
            'TERMINATED',
            'FAILED'
        )),
    version BIGINT NOT NULL DEFAULT 1
        CHECK (version > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_virtual_machines_tenant_id
    ON virtual_machines(tenant_id);

CREATE INDEX idx_virtual_machines_host_id
    ON virtual_machines(host_id);

CREATE INDEX idx_virtual_machines_state
    ON virtual_machines(state);

-- +goose Down

DROP TABLE virtual_machines;

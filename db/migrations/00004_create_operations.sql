
-- +goose Up

-- Required as the referenced columns of the composite foreign key.
ALTER TABLE virtual_machines
    ADD CONSTRAINT virtual_machines_tenant_id_id_key
    UNIQUE (tenant_id, id);

CREATE TABLE operations (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL
        REFERENCES tenants(id) ON DELETE RESTRICT,
    vm_id TEXT,
    operation_type TEXT NOT NULL
        CHECK (operation_type IN (
            'CREATE_VM',
            'START_VM',
            'STOP_VM',
            'TERMINATE_VM'
        )),
    status TEXT NOT NULL DEFAULT 'PENDING'
        CHECK (status IN (
            'PENDING',
            'RUNNING',
            'SUCCEEDED',
            'FAILED'
        )),
    error_message TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT operations_tenant_vm_fk
        FOREIGN KEY (tenant_id, vm_id)
        REFERENCES virtual_machines(tenant_id, id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_operations_tenant_id
    ON operations(tenant_id);

CREATE INDEX idx_operations_vm_id
    ON operations(vm_id);

CREATE INDEX idx_operations_status
    ON operations(status);

-- +goose Down

DROP TABLE operations;

ALTER TABLE virtual_machines
    DROP CONSTRAINT virtual_machines_tenant_id_id_key;


-- +goose Up

-- Ensure an operation can only be referenced together with its tenant.
ALTER TABLE operations
    ADD CONSTRAINT operations_tenant_id_id_key
    UNIQUE (tenant_id, id);

CREATE TABLE idempotency_keys (
    tenant_id TEXT NOT NULL
        REFERENCES tenants(id) ON DELETE RESTRICT,

    idempotency_key TEXT NOT NULL
        CHECK (length(trim(idempotency_key)) > 0),

    request_fingerprint TEXT NOT NULL
        CHECK (request_fingerprint ~ '^[0-9a-f]{64}$'),

    operation_id TEXT NOT NULL,

    status TEXT NOT NULL DEFAULT 'IN_PROGRESS'
        CHECK (status IN ('IN_PROGRESS', 'COMPLETED')),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    expires_at TIMESTAMPTZ NOT NULL,

    CONSTRAINT idempotency_keys_pk
        PRIMARY KEY (tenant_id, idempotency_key),

    CONSTRAINT idempotency_tenant_operation_fk
        FOREIGN KEY (tenant_id, operation_id)
        REFERENCES operations(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT idempotency_expiry_check
        CHECK (expires_at > created_at)
);

CREATE INDEX idx_idempotency_keys_tenant_operation
    ON idempotency_keys(tenant_id, operation_id);

CREATE INDEX idx_idempotency_keys_expires_at
    ON idempotency_keys(expires_at);

-- +goose Down

DROP TABLE idempotency_keys;

ALTER TABLE operations
    DROP CONSTRAINT operations_tenant_id_id_key;

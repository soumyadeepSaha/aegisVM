-- +goose Up

CREATE TABLE jobs (
    id TEXT PRIMARY KEY,

    tenant_id TEXT NOT NULL,

    operation_id TEXT NOT NULL,

    job_type TEXT NOT NULL
        CHECK (job_type IN (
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

    attempts INTEGER NOT NULL DEFAULT 0
        CHECK (attempts >= 0),

    max_attempts INTEGER NOT NULL DEFAULT 5
        CHECK (max_attempts > 0),

    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    locked_by TEXT,
    locked_until TIMESTAMPTZ,
    lease_token TEXT,

    last_error TEXT,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT jobs_tenant_operation_unique
        UNIQUE (tenant_id, operation_id),

    CONSTRAINT jobs_tenant_operation_fk
        FOREIGN KEY (tenant_id, operation_id)
        REFERENCES operations(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT jobs_attempts_limit_check
        CHECK (attempts <= max_attempts),

    CONSTRAINT jobs_lease_consistency_check
        CHECK (
            (
                status = 'RUNNING'
                AND locked_by IS NOT NULL
                AND locked_until IS NOT NULL
                AND lease_token IS NOT NULL
            )
            OR
            (
                status <> 'RUNNING'
                AND locked_by IS NULL
                AND locked_until IS NULL
                AND lease_token IS NULL
            )
        )
);

-- Efficiently find jobs that are ready to execute.
CREATE INDEX idx_jobs_pending_available
    ON jobs(available_at, created_at)
    WHERE status = 'PENDING';

-- Efficiently find jobs whose worker leases have expired.
CREATE INDEX idx_jobs_running_lease
    ON jobs(locked_until)
    WHERE status = 'RUNNING';

-- Useful for inspecting jobs belonging to a tenant.
CREATE INDEX idx_jobs_tenant_id
    ON jobs(tenant_id);

-- +goose Down

DROP TABLE jobs;

-- +goose Up

-- Required for tenant-safe references from billing entries.
ALTER TABLE usage_sessions
ADD CONSTRAINT usage_sessions_tenant_id_id_key
UNIQUE (tenant_id, id);

-- Immutable record of each billed usage interval.
CREATE TABLE billing_ledger_entries (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,

    tenant_id TEXT NOT NULL,
    usage_session_id TEXT NOT NULL,

    -- Deterministic UTC-hour identity.
    period_start TIMESTAMPTZ NOT NULL,
    period_end TIMESTAMPTZ NOT NULL,

    -- Actual portion of the session charged in this interval.
    billable_started_at TIMESTAMPTZ NOT NULL,
    billable_ended_at TIMESTAMPTZ NOT NULL,
    billable_seconds INTEGER NOT NULL
        CHECK (billable_seconds BETWEEN 1 AND 3600),

    -- Resource snapshots.
    cpu INTEGER NOT NULL CHECK (cpu > 0),
    memory_mb BIGINT NOT NULL CHECK (memory_mb > 0),

    -- Rate snapshots in minor currency units.
    -- CPU rate: per vCPU-hour.
    -- Memory rate: per GiB-hour.
    cpu_rate_minor_per_vcpu_hour BIGINT NOT NULL
        CHECK (cpu_rate_minor_per_vcpu_hour >= 0),

    memory_rate_minor_per_gib_hour BIGINT NOT NULL
        CHECK (memory_rate_minor_per_gib_hour >= 0),

    currency TEXT NOT NULL
        CHECK (currency ~ '^[A-Z]{3}$'),

    -- Calculated charge components.
    cpu_amount_minor BIGINT NOT NULL
        CHECK (cpu_amount_minor >= 0),

    memory_amount_minor BIGINT NOT NULL
        CHECK (memory_amount_minor >= 0),

    amount_minor BIGINT GENERATED ALWAYS AS (
        cpu_amount_minor + memory_amount_minor
    ) STORED,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT billing_ledger_usage_session_fk
        FOREIGN KEY (tenant_id, usage_session_id)
        REFERENCES usage_sessions(tenant_id, id)
        ON DELETE RESTRICT,

    CONSTRAINT billing_ledger_period_check
        CHECK (
            EXTRACT(EPOCH FROM (period_end - period_start)) = 3600
            AND date_trunc(
                'hour',
                period_start AT TIME ZONE 'UTC'
            ) = period_start AT TIME ZONE 'UTC'
        ),

    CONSTRAINT billing_ledger_billable_window_check
        CHECK (
            billable_started_at >= period_start
            AND billable_ended_at <= period_end
            AND billable_ended_at > billable_started_at
            AND billable_seconds = CEIL(
                EXTRACT(EPOCH FROM (
                    billable_ended_at - billable_started_at
                ))
            )
        ),

    -- A session can be charged only once for a particular UTC hour.
    CONSTRAINT billing_ledger_interval_unique
        UNIQUE (tenant_id, usage_session_id, period_start)
);

CREATE INDEX idx_billing_ledger_tenant_created
    ON billing_ledger_entries(tenant_id, created_at DESC);

CREATE INDEX idx_billing_ledger_session_period
    ON billing_ledger_entries(
        tenant_id,
        usage_session_id,
        period_start
    );

-- Prevent modification of historical financial records.
-- +goose StatementBegin
CREATE FUNCTION prevent_billing_ledger_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'billing ledger entries are immutable';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER billing_ledger_no_update_delete
    BEFORE UPDATE OR DELETE ON billing_ledger_entries
    FOR EACH ROW
    EXECUTE FUNCTION prevent_billing_ledger_mutation();

CREATE TRIGGER billing_ledger_no_truncate
    BEFORE TRUNCATE ON billing_ledger_entries
    FOR EACH STATEMENT
    EXECUTE FUNCTION prevent_billing_ledger_mutation();


-- +goose Down

DROP TRIGGER IF EXISTS billing_ledger_no_truncate
    ON billing_ledger_entries;

DROP TRIGGER IF EXISTS billing_ledger_no_update_delete
    ON billing_ledger_entries;

DROP FUNCTION IF EXISTS prevent_billing_ledger_mutation();

DROP TABLE IF EXISTS billing_ledger_entries;

ALTER TABLE usage_sessions
DROP CONSTRAINT IF EXISTS usage_sessions_tenant_id_id_key;

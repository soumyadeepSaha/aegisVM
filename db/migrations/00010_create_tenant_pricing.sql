
-- +goose Up

CREATE TABLE tenant_pricing (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,

    tenant_id TEXT NOT NULL
        REFERENCES tenants(id) ON DELETE RESTRICT,

    cpu_rate_minor_per_vcpu_hour BIGINT NOT NULL
        CHECK (cpu_rate_minor_per_vcpu_hour >= 0),

    memory_rate_minor_per_gib_hour BIGINT NOT NULL
        CHECK (memory_rate_minor_per_gib_hour >= 0),

    currency TEXT NOT NULL
        CHECK (currency ~ '^[A-Z]{3}$'),

    effective_from TIMESTAMPTZ NOT NULL
        CHECK (
            date_trunc('hour', effective_from AT TIME ZONE 'UTC')
            = effective_from AT TIME ZONE 'UTC'
        ),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT tenant_pricing_tenant_effective_unique
        UNIQUE (tenant_id, effective_from),

    CONSTRAINT tenant_pricing_tenant_id_unique
        UNIQUE (tenant_id, id)
);

CREATE INDEX idx_tenant_pricing_effective_lookup
    ON tenant_pricing (tenant_id, effective_from DESC);

-- Pricing records are immutable.
-- Insert a new row for every rate change.

-- +goose StatementBegin
CREATE FUNCTION prevent_tenant_pricing_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'tenant pricing records are immutable';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER tenant_pricing_immutable
BEFORE UPDATE OR DELETE ON tenant_pricing
FOR EACH ROW
EXECUTE FUNCTION prevent_tenant_pricing_mutation();

CREATE TRIGGER tenant_pricing_no_truncate
BEFORE TRUNCATE ON tenant_pricing
FOR EACH STATEMENT
EXECUTE FUNCTION prevent_tenant_pricing_mutation();

-- +goose Down

DROP TRIGGER tenant_pricing_no_truncate ON tenant_pricing;
DROP TRIGGER tenant_pricing_immutable ON tenant_pricing;
DROP FUNCTION prevent_tenant_pricing_mutation();
DROP TABLE tenant_pricing;

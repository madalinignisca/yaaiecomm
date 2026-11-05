-- Product revision history (JSONB snapshots of full product state)
CREATE TABLE product_revisions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id      UUID NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    revision        INT NOT NULL,
    snapshot        JSONB NOT NULL,
    change_summary  TEXT NOT NULL DEFAULT '',
    created_by      UUID REFERENCES admin_users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX idx_product_revisions_product_revision ON product_revisions(product_id, revision);
CREATE INDEX idx_product_revisions_product_id ON product_revisions(product_id);
CREATE INDEX idx_product_revisions_created_at ON product_revisions(created_at);

-- Price change log (lightweight table for Omnibus Directive compliance)
CREATE TABLE product_price_log (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id  UUID NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    variant_id  UUID REFERENCES product_variants(id) ON DELETE CASCADE,
    price       NUMERIC(12,2) NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_product_price_log_product ON product_price_log(product_id, recorded_at);
CREATE INDEX idx_product_price_log_variant ON product_price_log(variant_id, recorded_at);

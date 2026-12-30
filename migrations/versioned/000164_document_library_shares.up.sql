-- Per-organization opt-in. No inferred grants from knowledge base shares.
CREATE TABLE document_library_shares (
    source_tenant_id BIGINT NOT NULL,
    organization_id VARCHAR(36) NOT NULL,
    origin_member_id VARCHAR(36) NOT NULL,
    created_by VARCHAR(36) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (source_tenant_id, organization_id)
);
CREATE INDEX idx_library_share_org ON document_library_shares(organization_id);
ALTER TABLE document_library_route_runs ADD COLUMN caller_tenant_id BIGINT NOT NULL DEFAULT 0;
CREATE TABLE document_library_events (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    caller_tenant_id BIGINT NOT NULL,
    user_id VARCHAR(36) NOT NULL,
    organization_id VARCHAR(36) NOT NULL,
    action VARCHAR(128) NOT NULL,
    targets TEXT NOT NULL,
    status INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_library_event_tenant ON document_library_events(tenant_id, created_at);

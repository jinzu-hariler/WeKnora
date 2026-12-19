-- A family ID is the original knowledge ID. Archive bytes belong to individual
-- knowledge rows. Changes to the effective version only append decisions.
CREATE TABLE master_revisions (
    knowledge_id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    family_id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    previous_id VARCHAR(36) NOT NULL DEFAULT '',
    file_name TEXT NOT NULL,
    file_hash VARCHAR(128) NOT NULL,
    file_size BIGINT NOT NULL,
    actor VARCHAR(64) NOT NULL,
    note TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (tenant_id, kb_id, family_id, version)
);

CREATE TABLE master_decisions (
    tenant_id BIGINT NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    family_id VARCHAR(36) NOT NULL,
    seq INTEGER NOT NULL,
    version INTEGER NOT NULL,
    action VARCHAR(16) NOT NULL,
    actor VARCHAR(64) NOT NULL,
    reason TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    effective_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, kb_id, family_id, seq),
    FOREIGN KEY (tenant_id, kb_id, family_id, version)
        REFERENCES master_revisions (tenant_id, kb_id, family_id, version)
);

ALTER TABLE document_media_exports ADD COLUMN web_state VARCHAR(20) NOT NULL DEFAULT '';
ALTER TABLE document_media_exports ADD COLUMN web_payload TEXT NOT NULL DEFAULT '';
ALTER TABLE document_media_exports ADD COLUMN web_token VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE document_media_exports ADD COLUMN web_until BIGINT NOT NULL DEFAULT 0;
ALTER TABLE document_media_exports ADD COLUMN web_attempts INTEGER NOT NULL DEFAULT 0;

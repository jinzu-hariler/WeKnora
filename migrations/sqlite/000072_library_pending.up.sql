CREATE TABLE IF NOT EXISTS document_library_pending (
  id TEXT PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  created_by TEXT NOT NULL,
  file_name TEXT NOT NULL,
  folder_path TEXT NOT NULL DEFAULT '',
  file_hash TEXT NOT NULL,
  file_size BIGINT NOT NULL,
  object_path TEXT NOT NULL,
  skipped BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE (tenant_id, file_hash)
);

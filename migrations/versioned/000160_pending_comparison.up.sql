ALTER TABLE document_library_pending ADD COLUMN comparison TEXT;
ALTER TABLE document_library_pending ADD COLUMN preview TEXT NOT NULL DEFAULT '';

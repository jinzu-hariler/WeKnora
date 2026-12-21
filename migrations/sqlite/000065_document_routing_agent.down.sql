DROP TABLE document_library_route_runs;
ALTER TABLE document_library_routing DROP COLUMN threshold;
ALTER TABLE document_library_routing DROP COLUMN media_rule;
ALTER TABLE document_library_routing DROP COLUMN advisor_rule;
ALTER TABLE document_library_routing DROP COLUMN prompt;
ALTER TABLE document_library_routing DROP COLUMN model_id;

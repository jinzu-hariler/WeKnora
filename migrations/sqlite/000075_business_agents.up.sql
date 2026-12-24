CREATE TABLE IF NOT EXISTS business_agent_controls (
 tenant_id BIGINT NOT NULL,
 agent TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('running','paused','stopped')),
 PRIMARY KEY(tenant_id,agent)
);

CREATE TABLE IF NOT EXISTS runtime_config_sections (
    section_key VARCHAR(64) PRIMARY KEY,
    payload_json TEXT NOT NULL,
    revision VARCHAR(64) NOT NULL,
    updated_at BIGINT NOT NULL
);

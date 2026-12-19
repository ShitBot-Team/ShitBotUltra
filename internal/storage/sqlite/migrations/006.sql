CREATE TABLE IF NOT EXISTS runtime_config_sections (
    section_key TEXT PRIMARY KEY,
    payload_json TEXT NOT NULL,
    revision TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

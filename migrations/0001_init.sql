-- AshTik Manager initial schema.
-- Timestamps are Unix seconds (UTC). Schedules are stored as local wall-clock
-- strings and interpreted in the configured IANA timezone.

CREATE TABLE users (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    username            TEXT NOT NULL UNIQUE,
    password_hash       TEXT NOT NULL,
    password_changed_at INTEGER NOT NULL DEFAULT 0,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);

CREATE TABLE sessions (
    id           TEXT PRIMARY KEY, -- sha256(token), the token itself is never stored
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf_token   TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    ip           TEXT NOT NULL DEFAULT '',
    user_agent   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE device_groups (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    color       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE devices (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    host                 TEXT NOT NULL,
    port                 INTEGER NOT NULL DEFAULT 22,
    username             TEXT NOT NULL,
    group_id             INTEGER REFERENCES device_groups(id) ON DELETE SET NULL,
    description          TEXT NOT NULL DEFAULT '',
    monitoring_enabled   INTEGER NOT NULL DEFAULT 1,
    poll_interval        INTEGER NOT NULL DEFAULT 30,
    check_interval       INTEGER NOT NULL DEFAULT 15,
    info_interval        INTEGER NOT NULL DEFAULT 600,
    interface_interval   INTEGER NOT NULL DEFAULT 60,
    log_interval         INTEGER NOT NULL DEFAULT 60,
    update_check_interval INTEGER NOT NULL DEFAULT 86400,
    update_check_time    TEXT NOT NULL DEFAULT '10:00',
    channel              TEXT NOT NULL DEFAULT 'long-term',
    auto_update          INTEGER NOT NULL DEFAULT 0,
    update_delay_days    INTEGER NOT NULL DEFAULT 3,
    maintenance_start    TEXT NOT NULL DEFAULT '03:00',
    maintenance_end      TEXT NOT NULL DEFAULT '05:00',
    allowed_weekdays     TEXT NOT NULL DEFAULT '1,2,3,4,5,6,7',
    priority             INTEGER NOT NULL DEFAULT 100,
    critical             INTEGER NOT NULL DEFAULT 0,
    allow_critical_auto  INTEGER NOT NULL DEFAULT 0,
    routerboot_auto      INTEGER NOT NULL DEFAULT 0,
    backup_enabled       INTEGER NOT NULL DEFAULT 1,
    backup_schedule      TEXT NOT NULL DEFAULT '03:00',
    backup_retention_days INTEGER NOT NULL DEFAULT 30,
    notifications_enabled INTEGER NOT NULL DEFAULT 1,
    monitor_interfaces   TEXT NOT NULL DEFAULT '[]',
    check_targets        TEXT NOT NULL DEFAULT '[]',
    host_key             TEXT NOT NULL DEFAULT '',
    host_key_fingerprint TEXT NOT NULL DEFAULT '',
    host_key_approved_at INTEGER NOT NULL DEFAULT 0,
    host_key_changed_at  INTEGER NOT NULL DEFAULT 0,
    status               TEXT NOT NULL DEFAULT 'unknown',
    status_since         INTEGER NOT NULL DEFAULT 0,
    status_detail        TEXT NOT NULL DEFAULT '',
    last_seen_at         INTEGER NOT NULL DEFAULT 0,
    last_poll_at         INTEGER NOT NULL DEFAULT 0,
    last_poll_ok_at      INTEGER NOT NULL DEFAULT 0,
    last_update_check_at INTEGER NOT NULL DEFAULT 0,
    last_error           TEXT NOT NULL DEFAULT '',
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    next_poll_at         INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL
);
CREATE UNIQUE INDEX idx_devices_host ON devices(host, port);
CREATE INDEX idx_devices_group ON devices(group_id);
CREATE INDEX idx_devices_status ON devices(status);

CREATE TABLE device_credentials (
    device_id    TEXT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    password_enc BLOB NOT NULL,
    updated_at   INTEGER NOT NULL
);

CREATE TABLE tags (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL UNIQUE,
    color      TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE TABLE device_tags (
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    tag_id    INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (device_id, tag_id)
);

CREATE TABLE device_dependencies (
    device_id     TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    depends_on_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    PRIMARY KEY (device_id, depends_on_id),
    CHECK (device_id <> depends_on_id)
);

CREATE TABLE device_info (
    device_id          TEXT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    identity           TEXT NOT NULL DEFAULT '',
    board_name         TEXT NOT NULL DEFAULT '',
    model              TEXT NOT NULL DEFAULT '',
    serial             TEXT NOT NULL DEFAULT '',
    architecture       TEXT NOT NULL DEFAULT '',
    cpu_model          TEXT NOT NULL DEFAULT '',
    cpu_count          INTEGER NOT NULL DEFAULT 0,
    cpu_frequency      INTEGER NOT NULL DEFAULT 0,
    ram_total          INTEGER NOT NULL DEFAULT 0,
    disk_total         INTEGER NOT NULL DEFAULT 0,
    ros_version        TEXT NOT NULL DEFAULT '',
    ros_channel        TEXT NOT NULL DEFAULT '',
    routerboot_current TEXT NOT NULL DEFAULT '',
    routerboot_upgrade TEXT NOT NULL DEFAULT '',
    routerboard        INTEGER NOT NULL DEFAULT 0,
    packages           TEXT NOT NULL DEFAULT '[]',
    health             TEXT NOT NULL DEFAULT '{}',
    features           TEXT NOT NULL DEFAULT '{}',
    uptime_seconds     INTEGER NOT NULL DEFAULT 0,
    temperature        REAL,
    voltage            REAL,
    collected_at       INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE device_interfaces (
    device_id  TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    type       TEXT NOT NULL DEFAULT '',
    comment    TEXT NOT NULL DEFAULT '',
    mac        TEXT NOT NULL DEFAULT '',
    mtu        INTEGER NOT NULL DEFAULT 0,
    running    INTEGER NOT NULL DEFAULT 0,
    disabled   INTEGER NOT NULL DEFAULT 0,
    link_speed INTEGER NOT NULL DEFAULT 0,
    rx_bytes   INTEGER NOT NULL DEFAULT 0,
    tx_bytes   INTEGER NOT NULL DEFAULT 0,
    rx_packets INTEGER NOT NULL DEFAULT 0,
    tx_packets INTEGER NOT NULL DEFAULT 0,
    rx_errors  INTEGER NOT NULL DEFAULT 0,
    tx_errors  INTEGER NOT NULL DEFAULT 0,
    rx_drops   INTEGER NOT NULL DEFAULT 0,
    tx_drops   INTEGER NOT NULL DEFAULT 0,
    first_seen INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL,
    PRIMARY KEY (device_id, name)
);

CREATE TABLE device_metrics (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id   TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    ts          INTEGER NOT NULL,
    cpu_load    REAL,
    ram_used    INTEGER,
    ram_total   INTEGER,
    disk_used   INTEGER,
    disk_total  INTEGER,
    temperature REAL,
    uptime      INTEGER,
    ping_rtt    REAL,
    ping_loss   REAL,
    rx_bps      REAL,
    tx_bps      REAL,
    rx_pps      REAL,
    tx_pps      REAL
);
CREATE INDEX idx_device_metrics_dev_ts ON device_metrics(device_id, ts);

CREATE TABLE interface_metrics (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id  TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    ts         INTEGER NOT NULL,
    rx_bps     REAL,
    tx_bps     REAL,
    rx_pps     REAL,
    tx_pps     REAL,
    rx_errors  INTEGER,
    tx_errors  INTEGER,
    rx_drops   INTEGER,
    tx_drops   INTEGER
);
CREATE INDEX idx_interface_metrics_dev_name_ts ON interface_metrics(device_id, name, ts);
CREATE INDEX idx_interface_metrics_ts ON interface_metrics(ts);

CREATE TABLE update_candidates (
    device_id        TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    channel          TEXT NOT NULL,
    version          TEXT NOT NULL,
    installed_version TEXT NOT NULL DEFAULT '',
    first_seen_at    INTEGER NOT NULL,
    last_seen_at     INTEGER NOT NULL,
    notified_at      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (device_id, version)
);

CREATE TABLE update_history (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id    TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    job_id       TEXT NOT NULL DEFAULT '',
    kind         TEXT NOT NULL,
    from_version TEXT NOT NULL DEFAULT '',
    to_version   TEXT NOT NULL DEFAULT '',
    channel      TEXT NOT NULL DEFAULT '',
    started_at   INTEGER NOT NULL,
    finished_at  INTEGER NOT NULL DEFAULT 0,
    result       TEXT NOT NULL DEFAULT 'running',
    message      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_update_history_device ON update_history(device_id, started_at);

CREATE TABLE backups (
    id                TEXT PRIMARY KEY,
    device_id         TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL,
    reason            TEXT NOT NULL,
    job_id            TEXT NOT NULL DEFAULT '',
    path              TEXT NOT NULL,
    size              INTEGER NOT NULL DEFAULT 0,
    sha256            TEXT NOT NULL DEFAULT '',
    password_enc      BLOB,
    ros_version       TEXT NOT NULL DEFAULT '',
    routerboot_version TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    serial            TEXT NOT NULL DEFAULT '',
    identity          TEXT NOT NULL DEFAULT '',
    result            TEXT NOT NULL DEFAULT 'success',
    error             TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL
);
CREATE INDEX idx_backups_device ON backups(device_id, created_at);
CREATE INDEX idx_backups_created ON backups(created_at);

CREATE TABLE config_snapshots (
    id         TEXT PRIMARY KEY,
    device_id  TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    backup_id  TEXT NOT NULL DEFAULT '',
    content    TEXT NOT NULL,
    size       INTEGER NOT NULL DEFAULT 0,
    sha256     TEXT NOT NULL DEFAULT '',
    reason     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_snapshots_device ON config_snapshots(device_id, created_at);

CREATE TABLE jobs (
    id               TEXT PRIMARY KEY,
    type             TEXT NOT NULL,
    device_id        TEXT REFERENCES devices(id) ON DELETE CASCADE,
    initiator        TEXT NOT NULL DEFAULT 'admin',
    status           TEXT NOT NULL,
    stage            TEXT NOT NULL DEFAULT '',
    progress         INTEGER NOT NULL DEFAULT 0,
    priority         INTEGER NOT NULL DEFAULT 100,
    message          TEXT NOT NULL DEFAULT '',
    error            TEXT NOT NULL DEFAULT '',
    payload          TEXT NOT NULL DEFAULT '{}',
    result           TEXT NOT NULL DEFAULT '{}',
    scheduled_at     INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    started_at       INTEGER NOT NULL DEFAULT 0,
    finished_at      INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL,
    cancel_requested INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_jobs_status ON jobs(status);
CREATE INDEX idx_jobs_device ON jobs(device_id, created_at);
CREATE INDEX idx_jobs_created ON jobs(created_at);

CREATE TABLE job_events (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id  TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    ts      INTEGER NOT NULL,
    stage   TEXT NOT NULL DEFAULT '',
    level   TEXT NOT NULL DEFAULT 'info',
    message TEXT NOT NULL
);
CREATE INDEX idx_job_events_job ON job_events(job_id, ts);

CREATE TABLE notifications (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at INTEGER NOT NULL,
    level      TEXT NOT NULL,
    type       TEXT NOT NULL,
    title      TEXT NOT NULL,
    body       TEXT NOT NULL DEFAULT '',
    params     TEXT NOT NULL DEFAULT '{}',
    device_id  TEXT,
    job_id     TEXT,
    read_at    INTEGER NOT NULL DEFAULT 0,
    dedupe_key TEXT
);
CREATE UNIQUE INDEX idx_notifications_dedupe ON notifications(dedupe_key) WHERE dedupe_key IS NOT NULL;
CREATE INDEX idx_notifications_created ON notifications(created_at);

CREATE TABLE notification_channels (
    id         TEXT PRIMARY KEY,
    kind       TEXT NOT NULL,
    name       TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    config_enc BLOB NOT NULL,
    min_level  TEXT NOT NULL DEFAULT 'info',
    events     TEXT NOT NULL DEFAULT '[]',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE notification_deliveries (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    notification_id INTEGER NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
    channel_id      TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'pending',
    attempts        INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    next_attempt_at INTEGER NOT NULL,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    UNIQUE(notification_id, channel_id)
);
CREATE INDEX idx_deliveries_due ON notification_deliveries(status, next_attempt_at);

CREATE TABLE audit_log (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    ts        INTEGER NOT NULL,
    actor     TEXT NOT NULL DEFAULT '',
    action    TEXT NOT NULL,
    target    TEXT NOT NULL DEFAULT '',
    result    TEXT NOT NULL DEFAULT 'success',
    client_ip TEXT NOT NULL DEFAULT '',
    details   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_audit_ts ON audit_log(ts);
CREATE INDEX idx_audit_action ON audit_log(action, ts);

CREATE TABLE update_queue_state (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    paused        INTEGER NOT NULL DEFAULT 0,
    paused_reason TEXT NOT NULL DEFAULT '',
    paused_at     INTEGER NOT NULL DEFAULT 0
);
INSERT INTO update_queue_state (id, paused) VALUES (1, 0);

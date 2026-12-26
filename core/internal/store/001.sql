CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL, checksum TEXT NOT NULL);
CREATE TABLE settings(key TEXT PRIMARY KEY,value_json TEXT NOT NULL CHECK(json_valid(value_json)),revision INTEGER NOT NULL CHECK(revision>0),updated_at TEXT NOT NULL);
INSERT INTO settings VALUES ('ui','{"theme":"light","language":"ru","scale":100}',1,strftime('%Y-%m-%dT%H:%M:%fZ','now'));
CREATE TABLE notifications(id TEXT PRIMARY KEY,profile_id TEXT,severity TEXT NOT NULL,message_key TEXT NOT NULL,args_json TEXT NOT NULL,created_at TEXT NOT NULL,expires_at TEXT,state TEXT NOT NULL,action_ref TEXT);
CREATE INDEX recent ON notifications(created_at);
CREATE TABLE jobs(id TEXT PRIMARY KEY,profile_id TEXT,session_generation INTEGER,kind TEXT NOT NULL,status TEXT NOT NULL,current_bytes TEXT,total_bytes TEXT,result_ref TEXT,error_code TEXT,metadata_json TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE INDEX job_status ON jobs(status);

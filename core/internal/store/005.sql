CREATE TABLE docker_pending(daemon TEXT PRIMARY KEY,id TEXT NOT NULL,owner TEXT NOT NULL,unlock INTEGER NOT NULL);
CREATE TABLE log_sessions(scope TEXT NOT NULL,id TEXT PRIMARY KEY,day TEXT NOT NULL,last INTEGER NOT NULL,completed INTEGER NOT NULL DEFAULT 0);
CREATE INDEX session_time ON log_sessions(scope,last);
CREATE TABLE log_events(seq INTEGER PRIMARY KEY,session TEXT NOT NULL,correlation TEXT NOT NULL,phase TEXT NOT NULL,line TEXT NOT NULL,UNIQUE(correlation,phase));
CREATE INDEX event_session ON log_events(session,seq);
CREATE TABLE log_dirty(scope TEXT NOT NULL,day TEXT NOT NULL,PRIMARY KEY(scope,day));
CREATE TABLE agent_install(scope TEXT PRIMARY KEY, digest TEXT NOT NULL,version TEXT NOT NULL,previous TEXT NOT NULL DEFAULT '',old_version TEXT NOT NULL DEFAULT '');
CREATE TABLE audit_sources(scope TEXT NOT NULL, policy TEXT NOT NULL, profile TEXT NOT NULL, PRIMARY KEY(scope,policy));

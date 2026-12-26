CREATE TABLE trash_index(scope TEXT NOT NULL, id TEXT NOT NULL, location TEXT NOT NULL, original TEXT NOT NULL, stamp TEXT NOT NULL, deleted INTEGER NOT NULL, PRIMARY KEY(scope,id), UNIQUE(scope,location));
CREATE TABLE staging(scope TEXT NOT NULL, dir TEXT NOT NULL, marker TEXT NOT NULL, PRIMARY KEY(scope,dir));

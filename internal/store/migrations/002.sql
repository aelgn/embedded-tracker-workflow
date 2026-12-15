ALTER TABLE issues ADD COLUMN lease_owner TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN lease_expires_at TEXT;

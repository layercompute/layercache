package actionscache

// An identity belongs to exactly one pending reservation or committed entry.
// The deferred keys allow commit and cleanup to replace the parent in any
// order inside their transaction. A team publication is an independent job
// that may outlive local eviction.
var actionsIdentityV1 = []string{
	`CREATE UNIQUE INDEX actions_reservation_identity ON actions_reservations
        (id,repository,compatibility,ref_scope,cache_key,version)`,
	`CREATE UNIQUE INDEX actions_entry_identity ON actions_entries
        (id,repository,compatibility,ref_scope,cache_key,version)`,
	`ALTER TABLE actions_identities RENAME TO old_identities`,
	`CREATE TABLE actions_identities (
        repository TEXT NOT NULL, compatibility TEXT NOT NULL, ref_scope TEXT NOT NULL,
        cache_key TEXT NOT NULL, version TEXT NOT NULL,
        reservation_id INTEGER NOT NULL UNIQUE, committed INTEGER NOT NULL CHECK(committed IN (0,1)),
        pending_id INTEGER GENERATED ALWAYS AS (CASE WHEN committed=0 THEN reservation_id END) VIRTUAL,
        entry_id INTEGER GENERATED ALWAYS AS (CASE WHEN committed=1 THEN reservation_id END) VIRTUAL,
        PRIMARY KEY(repository,compatibility,ref_scope,cache_key,version),
        FOREIGN KEY(pending_id,repository,compatibility,ref_scope,cache_key,version)
          REFERENCES actions_reservations(id,repository,compatibility,ref_scope,cache_key,version)
          ON DELETE NO ACTION DEFERRABLE INITIALLY DEFERRED,
        FOREIGN KEY(entry_id,repository,compatibility,ref_scope,cache_key,version)
          REFERENCES actions_entries(id,repository,compatibility,ref_scope,cache_key,version)
          ON DELETE NO ACTION DEFERRABLE INITIALLY DEFERRED
    ) STRICT`,
	`INSERT INTO actions_identities SELECT repository,compatibility,ref_scope,cache_key,version,reservation_id,committed FROM old_identities`,
	`DROP TABLE old_identities`,
	`ALTER TABLE actions_chunks RENAME TO old_chunks`,
	`CREATE TABLE actions_chunks (
        reservation_id INTEGER NOT NULL REFERENCES actions_reservations(id) ON DELETE CASCADE,
        start_offset INTEGER NOT NULL CHECK(start_offset>=0),
        end_offset INTEGER NOT NULL CHECK(end_offset>=start_offset),
        path TEXT NOT NULL CHECK(length(path)>0),
        PRIMARY KEY(reservation_id,start_offset)
    ) STRICT`,
	`CREATE TRIGGER actions_chunk_range BEFORE INSERT ON actions_chunks
      WHEN EXISTS (SELECT 1 FROM actions_chunks WHERE reservation_id=NEW.reservation_id
          AND start_offset<=NEW.end_offset AND end_offset>=NEW.start_offset)
        OR EXISTS (SELECT 1 FROM actions_reservations WHERE id=NEW.reservation_id
          AND (NEW.end_offset>=maximum_size OR NEW.end_offset>=expected_size))
      BEGIN SELECT RAISE(ABORT,'invalid Actions chunk range'); END`,
	`CREATE TRIGGER actions_chunk_immutable BEFORE UPDATE ON actions_chunks
      BEGIN SELECT RAISE(ABORT,'Actions chunk is immutable'); END`,
	`INSERT INTO actions_chunks SELECT reservation_id,start_offset,end_offset,path FROM old_chunks`,
	`DROP TABLE old_chunks`,
}

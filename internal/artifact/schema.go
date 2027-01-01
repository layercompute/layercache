package artifact

// Existing files can contain millions of cache entries. Keep the hot tables
// and their indexes in place. Validate the existing graph once, then guard
// writes to immutable content fields only. LRU touches never fire these guards.
var artifactIdentityV1 = []string{
	`CREATE TEMP TABLE invalid_artifact_graph (invalid INTEGER NOT NULL CHECK(invalid=0)) STRICT`,
	`INSERT INTO invalid_artifact_graph SELECT 1 FROM artifacts
      WHERE typeof(digest)<>'text' OR length(digest)<>64 OR digest GLOB '*[^0-9a-f]*' OR typeof(size)<>'integer' OR size<0 LIMIT 1`,
	`INSERT INTO invalid_artifact_graph SELECT 1 FROM cache_entries e
      WHERE NOT EXISTS (SELECT 1 FROM artifacts a WHERE a.digest=e.digest AND a.size=e.size) LIMIT 1`,
	`INSERT INTO invalid_artifact_graph SELECT 1 FROM cache_entry_pins p
      WHERE NOT EXISTS (SELECT 1 FROM cache_entries e WHERE
        (e.integration,e.project,e.compatibility,e.native_key,e.version,e.ref_scope,e.digest,e.size)=
        (p.integration,p.project,p.compatibility,p.native_key,p.version,p.ref_scope,p.digest,p.size)) LIMIT 1`,
	`DROP TABLE invalid_artifact_graph`,
	`CREATE TRIGGER artifact_identity_insert BEFORE INSERT ON artifacts
      WHEN typeof(NEW.digest)<>'text' OR length(NEW.digest)<>64 OR NEW.digest GLOB '*[^0-9a-f]*'
        OR typeof(NEW.size)<>'integer' OR NEW.size<0
        OR EXISTS (SELECT 1 FROM artifacts WHERE digest=NEW.digest AND size<>NEW.size)
      BEGIN SELECT RAISE(ABORT,'invalid artifact digest or size'); END`,
	`CREATE TRIGGER artifact_identity_update BEFORE UPDATE OF digest,size ON artifacts
      BEGIN SELECT RAISE(ABORT,'artifact content is immutable'); END`,
	`CREATE TRIGGER entry_artifact_insert BEFORE INSERT ON cache_entries
      WHEN NOT EXISTS (SELECT 1 FROM artifacts WHERE digest=NEW.digest AND size=NEW.size)
      BEGIN SELECT RAISE(ABORT,'cache entry does not match artifact'); END`,
	`CREATE TRIGGER entry_artifact_update BEFORE UPDATE OF digest,size ON cache_entries
      BEGIN SELECT RAISE(ABORT,'cache entry content is immutable'); END`,
	`CREATE TRIGGER pin_target_insert BEFORE INSERT ON cache_entry_pins
      WHEN NOT EXISTS (SELECT 1 FROM cache_entries WHERE
        (integration,project,compatibility,native_key,version,ref_scope,digest,size)=
        (NEW.integration,NEW.project,NEW.compatibility,NEW.native_key,NEW.version,NEW.ref_scope,NEW.digest,NEW.size))
      BEGIN SELECT RAISE(ABORT,'pin does not match cache entry'); END`,
	`CREATE TRIGGER pin_target_update BEFORE UPDATE ON cache_entry_pins
      BEGIN SELECT RAISE(ABORT,'release pin before replacing it'); END`,
}

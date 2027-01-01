# Cache identity and schema upgrades

See the [glossary](../CONTEXT.md) for the distinction between cache entries,
artifacts and grants. These stores have different owners and lifetimes.

| Store | Authoritative fact | Rule |
| --- | --- | --- |
| Portal | A project's team and GitHub identity | A connection pins the project ID, team, repository name and numeric ID verified at connection time. |
| Local Cache | An artifact's digest and size | Every logical entry must name those exact bytes. A pin protects one exact entry for a namespace and owner. |
| Actions | A claim on a repository, compatibility profile, ref, key and version | A pending claim points to a reservation. A committed claim points to the entry. Chunks belong to the reservation and use inclusive byte offsets. |
| Cloud | Project ownership of objects and retention claims | Foreign keys include the project. A chunk belongs to a reservation and a pin belongs to an entry. Their numeric IDs are independent. |

An invitation can target a GitHub user who has never signed in. Membership
requires a local user record. Personal Cache access still requires the owner.
A project may lack a verified repository ID on an older installation. Leave
that project disconnected until the original ID is verified. Never infer it
from the current repository name. Disconnect before deliberate identity
changes and reconnect afterwards to issue a fresh revision.

A proxied upload starts without a digest or size and acquires both at staging.
A direct upload declares both up front. Direct transfers bind a principal and
entry together. A retained upload refers to a receipt in the same project.
The upload is temporary, so removing its receipt while it exists is forbidden.
An audit record and a queued Team publication may outlive local eviction.

## Rollout

1. Back up PostgreSQL and use SQLite backups that include committed WAL
   changes. Rehearse on restored copies. Use the same PostgreSQL 16 role,
   search path and extensions as the service. Run schema changes on a
   direct connection with DDL permissions, outside a transaction pooler.
2. Quiesce local writers. Open each local store with the new binary before
   resuming traffic. The first upgrade scans artifact identities and rebuilds
   the Actions identity and chunk tables. Allow room for the new indexes
   and journal. The existing startup cleanup of incomplete Actions uploads
   still runs after migration. No artifact bytes are rewritten by the migration.
3. Start one portal and cloud replica first. Portal version 1 updates the
   small connection and invitation tables in one transaction. Cloud version 1
   records the previous bootstrap schema. Version 2 builds indexes concurrently,
   allowing writers and older snapshots to finish before applying a two-second
   lock timeout to table alterations. It validates existing rows in separate
   transactions. Wait for both markers and successful startup before replacing
   other replicas. If startup restores missing transfer columns, it also
   reinstalls and validates their checks even when version 2 is recorded.
   Recover lost transfer identities from trusted records before retrying.
   Older binaries still use the same named columns.
4. Verify the migration markers and exercise a grant, a write, a read and
   release of a pin in a test project. The SQLite files owned by the artifact,
   Actions and Fleet schedule stores use independent user versions.

```sql
SELECT version FROM lc_portal_migrations ORDER BY version;
SELECT version FROM layercache_schema_migrations ORDER BY version;
-- Run separately on each standalone SQLite file.
PRAGMA user_version;
PRAGMA foreign_key_check;
```

If validation fails, stop rollout. SQLite rolls back the failed migration.
PostgreSQL may have installed some guards before finding a bad row. Keep those
guards in place, verify the original owner or digest against trusted records,
repair the inconsistency and rerun startup. If an interrupted concurrent index
build left an invalid index, inspect its definition and rebuild that specific
index concurrently before retrying. Never reassign a pin or connection based
on a matching display name. Roll binaries back only to a compatible writer.
Restoring a backup requires reconciling all writes since the backup.

## Verification

Run the artifact, Actions, cloud and portal package tests. For PostgreSQL use
the repository's isolated QA database variables and the dedicated loopback
portal test database. The cloud migration test starts sixteen independent
pools. The upgrade fixture seeds a mismatched pin, checks that validation fails,
repairs the fixture and reopens twice. These are source checks. They say
nothing about the contents or rollout status of a live installation.

package portal

import (
	"context"
	"database/sql"
)

// The team, repository name and numeric ID are what the administrator verified.
// Do not cascade a transfer or rename into that attestation. Disconnect first.
const connectionProject = `FOREIGN KEY(project_id,team_id,repository,repository_id)
    REFERENCES lc_portal_projects(id,team_id,repository,repository_id) ON DELETE RESTRICT ON UPDATE RESTRICT`
const connectionIdentity = `CHECK(app_id>0 AND installation_id>0 AND account_id>0 AND revision<>''
    AND repository_id=CAST(CAST(repository_id AS BIGINT) AS TEXT) AND CAST(repository_id AS BIGINT)>0)`
const inviteRole = `CHECK(role IN ('admin','writer','reader'))`

func migratePortal(ctx context.Context, db *sql.DB, sqlite bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exec := func(q string) error { _, err := tx.ExecContext(ctx, q); return err }
	if !sqlite {
		if err := exec("SET LOCAL lock_timeout='2s'"); err != nil {
			return err
		}
		if err := exec("SELECT pg_advisory_xact_lock(724369642114)"); err != nil {
			return err
		}
	}
	// The first SQLite statement is a write, so concurrent opens serialize
	// before inspecting the version, even on a previously empty database.
	if err := exec("CREATE TABLE IF NOT EXISTS lc_portal_migrations(version INTEGER PRIMARY KEY)"); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO lc_portal_migrations(version) VALUES(1) ON CONFLICT DO NOTHING")
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return tx.Commit()
	}
	if err := exec(`CREATE UNIQUE INDEX lc_portal_project_identity ON lc_portal_projects(id,team_id,repository,repository_id)`); err != nil {
		return err
	}
	// Keep both legacy feature columns so older control planes can still
	// connect and disconnect during rollout. Grants use the pairing policy.
	statements := []string{
		"ALTER TABLE lc_portal_connections ADD CONSTRAINT lc_connection_project " + connectionProject,
		"ALTER TABLE lc_portal_connections ADD CONSTRAINT lc_connection_identity " + connectionIdentity,
		"ALTER TABLE lc_portal_invites ADD CONSTRAINT lc_invite_role " + inviteRole,
	}
	if sqlite {
		statements = []string{
			"ALTER TABLE lc_portal_connections RENAME TO old_connections",
			`CREATE TABLE lc_portal_connections (
                project_id TEXT PRIMARY KEY, team_id TEXT NOT NULL, repository TEXT NOT NULL, repository_id TEXT NOT NULL,
                app_id INTEGER NOT NULL, installation_id INTEGER NOT NULL, account_id INTEGER NOT NULL,
                revision TEXT NOT NULL, fleet_project TEXT NOT NULL,
                xcode INTEGER NOT NULL CHECK(xcode IN (0,1)), gradle INTEGER NOT NULL CHECK(gradle IN (0,1)),
                ` + connectionProject + ", " + connectionIdentity + `
            ) STRICT`,
			`INSERT INTO lc_portal_connections SELECT project_id,team_id,repository,repository_id,
                app_id,installation_id,account_id,revision,fleet_project,xcode,gradle FROM old_connections`,
			"DROP TABLE old_connections",
			"ALTER TABLE lc_portal_invites RENAME TO old_invites",
			`CREATE TABLE lc_portal_invites (
                id TEXT PRIMARY KEY, team_id TEXT NOT NULL REFERENCES lc_portal_teams(id) ON DELETE RESTRICT,
                user_id TEXT NOT NULL, role TEXT NOT NULL ` + inviteRole + `, expires_at INTEGER NOT NULL, UNIQUE(team_id,user_id)
            ) STRICT`,
			"INSERT INTO lc_portal_invites SELECT id,team_id,user_id,role,expires_at FROM old_invites",
			"DROP TABLE old_invites",
		}
	}
	for _, q := range append(statements,
		"CREATE INDEX lc_portal_members_user ON lc_portal_members(user_id,team_id)",
		"CREATE INDEX lc_portal_invites_user ON lc_portal_invites(user_id,expires_at)",
		"CREATE INDEX lc_portal_invites_expiry ON lc_portal_invites(expires_at)",
	) {
		if err := exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

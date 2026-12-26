package portal

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/layercache/layercache/internal/githubapp"
)

// Only non-secret, verified coordinates are persisted. A new random revision
// invalidates issued grants even if an administrator reconnects the same App.
type connection struct {
	githubapp.Binding
	Project      string `json:"project"`
	Team         string `json:"-"`
	Repository   string `json:"repository"`
	RepositoryID string `json:"repositoryId"`
	Revision     string `json:"revision"`
	FleetProject string `json:"fleetProjectId,omitempty"`
	Xcode        bool   `json:"xcode"`
	Gradle       bool   `json:"gradle"`
}

func (s *Store) connection(ctx context.Context, project string) (connection, error) {
	var c connection
	err := s.db.QueryRowContext(ctx, `SELECT p.id,p.team_id,p.repository,p.repository_id,c.app_id,c.installation_id,c.account_id,c.revision,c.fleet_project,c.xcode,c.gradle
 FROM lc_portal_connections c JOIN lc_portal_projects p ON p.id=c.project_id AND p.team_id=c.team_id AND p.repository_id=c.repository_id AND p.repository=c.repository
 JOIN lc_portal_teams t ON t.id=p.team_id WHERE p.id=$1 AND t.kind='team'`, project).Scan(&c.Project, &c.Team, &c.Repository, &c.RepositoryID, &c.AppID, &c.InstallationID, &c.AccountID, &c.Revision, &c.FleetProject, &c.Xcode, &c.Gradle)
	return c, err
}

func (s *Store) changeConnection(ctx context.Context, user, action string, c connection) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	role, err := teamRole(ctx, tx, c.Team, user)
	if err != nil || role != "admin" {
		return ErrDenied
	}
	var matches int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM lc_portal_projects p JOIN lc_portal_teams t ON p.team_id=t.id WHERE p.id=$1 AND p.team_id=$2 AND p.repository=$3 AND p.repository_id=$4 AND t.kind='team'`, c.Project, c.Team, c.Repository, c.RepositoryID).Scan(&matches)
	if err != nil || matches != 1 {
		return ErrDenied
	}
	var result sql.Result
	switch action {
	case "connect":
		result, err = tx.ExecContext(ctx, `INSERT INTO lc_portal_connections(project_id,team_id,repository,repository_id,app_id,installation_id,account_id,revision,fleet_project,xcode,gradle) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'',FALSE,FALSE) ON CONFLICT DO NOTHING`, c.Project, c.Team, c.Repository, c.RepositoryID, c.AppID, c.InstallationID, c.AccountID, randomID(""))
	case "disconnect":
		result, err = tx.ExecContext(ctx, `DELETE FROM lc_portal_connections WHERE project_id=$1 AND revision=$2`, c.Project, c.Revision)
	case "builds":
		result, err = tx.ExecContext(ctx, `UPDATE lc_portal_connections SET fleet_project=$3,xcode=$4,gradle=$5,revision=$6 WHERE project_id=$1 AND revision=$2`, c.Project, c.Revision, c.FleetProject, c.Xcode, c.Gradle, randomID(""))
	default:
		return ErrInvalid
	}
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return ErrConflict
	}
	if err = audit(ctx, tx, c.Team, user, "integration."+action, c.Project); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Portal) integrationAdmin(r *http.Request, session Session) ([]Project, error) {
	team, err := p.dashboardTeam(r, session, r.PathValue("team"))
	if err != nil || team.Kind != "team" || team.Role != "admin" {
		return nil, ErrDenied
	}
	projects, err := p.dashboardProjects(r.Context(), session)
	if err != nil {
		return nil, err
	}
	var allowed []Project
	for _, project := range projects {
		if project.TeamID == team.ID && project.Role == "admin" {
			allowed = append(allowed, project)
		}
	}
	return allowed, nil
}

func (p *Portal) repositoryMoved(id string) bool {
	for _, op := range p.cfg.OperatorProjects {
		if op.RepositoryID == id && op.RepositoryMoved {
			return true
		}
	}
	return false
}

func (p *Portal) integrations(w http.ResponseWriter, r *http.Request, session Session) {
	projects, err := p.integrationAdmin(r, session)
	if err != nil {
		fail(w, err)
		return
	}
	type row struct {
		connection
		Paired string `json:"pairedFleetProjectId,omitempty"`
		Moved  bool   `json:"repositoryMoved,omitempty"`
		Reader bool   `json:"checkReader,omitempty"`
	}
	rows := []row{}
	for _, project := range projects {
		c, err := p.store.connection(r.Context(), project.ID)
		if errors.Is(err, sql.ErrNoRows) {
			c = connection{Project: project.ID, Repository: project.Repository, RepositoryID: project.RepositoryID}
		} else if err != nil {
			fail(w, err)
			return
		}
		rows = append(rows, row{connection: c, Paired: p.cfg.Fleet.paired(project.TeamID, project.ID, project.RepositoryID), Moved: p.repositoryMoved(project.RepositoryID), Reader: project.ID == p.appReaderProject})
	}
	installURL := ""
	if p.app.Load() != nil {
		installURL = p.app.Load().InstallURL()
	}
	org := ""
	if p.setupOperator(session, r.PathValue("team")) {
		org = p.cfg.AppSetup.Organization
	}
	jsonResponse(w, 200, map[string]any{"installUrl": installURL, "registrationOrganization": org, "registrationLogin": org != "" && p.cfg.AppSetup.DashboardLogin && p.cfg.GitHubClientID == "", "projects": rows})
}

func appFailure(w http.ResponseWriter, repository string, err error) {
	switch {
	case errors.Is(err, githubapp.ErrMoved):
		jsonResponse(w, 409, map[string]string{"error": "Repository moved or installation changed. Ask the operator to reconcile the pinned identity."})
	case errors.Is(err, githubapp.ErrTokenScope):
		jsonResponse(w, 403, map[string]string{"error": "LayerCache could not verify read-only access limited to " + repository + ". In GitHub, check the App permissions and try “Only select repositories” with this repository selected."})
	case errors.Is(err, githubapp.ErrAccess):
		jsonResponse(w, 403, map[string]string{"error": "Check the selected repository, its current owner, App permissions and your GitHub admin role."})
	default:
		jsonResponse(w, 503, map[string]string{"error": "GitHub verification unavailable. Try again later."})
	}
}

func (p *Portal) changeIntegration(w http.ResponseWriter, r *http.Request, session Session) {
	projects, err := p.integrationAdmin(r, session)
	if err != nil {
		fail(w, err)
		return
	}
	var input struct {
		Project  string `json:"project"`
		Action   string `json:"action"`
		Revision string `json:"revision"`
		Xcode    bool   `json:"xcode"`
		Gradle   bool   `json:"gradle"`
	}
	if readJSON(w, r, &input) != nil {
		fail(w, ErrInvalid)
		return
	}
	var project Project
	for _, v := range projects {
		if input.Project == v.ID {
			project = v
		}
	}
	if project.ID == "" {
		fail(w, ErrDenied)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	c, err := p.store.connection(ctx, project.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, err)
		return
	}
	if c.Revision != input.Revision {
		fail(w, ErrConflict)
		return
	}
	var pin *githubapp.Binding
	if c.Revision != "" {
		pin = &c.Binding
	}
	verify := true
	switch input.Action {
	case "connect":
		if pin != nil {
			fail(w, ErrConflict)
			return
		}
		c = connection{Project: project.ID, Team: project.TeamID, Repository: project.Repository, RepositoryID: project.RepositoryID}
	case "disconnect", "verify", "builds":
		if pin == nil {
			fail(w, ErrConflict)
			return
		}
		if input.Action == "disconnect" {
			verify = false
		}
		if input.Action == "builds" {
			verify = input.Xcode && !c.Xcode || input.Gradle && !c.Gradle
			if input.Xcode || input.Gradle {
				paired := p.cfg.Fleet.paired(c.Team, c.Project, c.RepositoryID)
				if paired == "" || (c.FleetProject != "" && c.FleetProject != paired) {
					fail(w, ErrDenied)
					return
				}
				c.FleetProject = paired
			} else {
				c.FleetProject = ""
			}
			c.Xcode, c.Gradle = input.Xcode, input.Gradle
		}
	default:
		fail(w, ErrInvalid)
		return
	}
	if verify {
		if p.repositoryMoved(c.RepositoryID) {
			appFailure(w, c.Repository, githubapp.ErrMoved)
			return
		}
		if p.app.Load() == nil {
			fail(w, ErrDenied)
			return
		}
		gh, err := p.app.Load().Open(ctx, c.Repository, c.RepositoryID, pin)
		if err != nil {
			appFailure(w, c.Repository, err)
			return
		}
		if err = gh.VerifyAdmin(ctx, session.User.Login, session.User.ID); err != nil {
			appFailure(w, c.Repository, err)
			return
		}
		c.Binding = gh.Binding
	}
	if input.Action != "verify" {
		if err = p.store.changeConnection(ctx, session.User.ID, input.Action, c); err != nil {
			fail(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// CheckReader only provides access to an explicitly connected operator project.
// Every planner batch gets its own scoped GitHub session.
type CheckReader struct {
	portal            *Portal
	project, repo, id string
}

// ConfigureCheckReader selects the single policy project before serving.
func (p *Portal) ConfigureCheckReader(project, repo, id string) *CheckReader {
	p.appReaderProject = project
	return &CheckReader{p, project, repo, id}
}
func (r *CheckReader) BeginEvidence(ctx context.Context) (http.RoundTripper, func(context.Context) bool, error) {
	p := r.portal
	c, err := p.store.connection(ctx, r.project)
	if err != nil || p.app.Load() == nil || c.Repository != r.repo || c.RepositoryID != r.id || p.repositoryMoved(r.id) {
		return nil, nil, ErrDenied
	}
	gh, err := p.app.Load().Open(ctx, c.Repository, c.RepositoryID, &c.Binding)
	if err != nil {
		return nil, nil, err
	}
	current := func(ctx context.Context) bool {
		live, err := p.store.connection(ctx, r.project)
		return err == nil && live == c
	}
	return gh, current, nil
}
func (r *CheckReader) RoundTrip(req *http.Request) (*http.Response, error) {
	gh, _, err := r.BeginEvidence(req.Context())
	if err != nil {
		return nil, err
	}
	return gh.RoundTrip(req)
}

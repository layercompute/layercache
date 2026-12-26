# Connect a repository to LayerCache

The [cloud dashboard](self-serve-cloud.md) uses one organization-owned GitHub
App for verified reads. Installation, project connection, check reuse and
build cache access are separate decisions. Registration leaves every project
disconnected. Existing CLI login, native cache membership and storage stay
in place.

## Register once

In the protected `serve-cloud` configuration, set the organization login,
numeric GitHub organization ID, imported team ID and its owner's numeric
GitHub user ID. The example uses synthetic coordinates and opts into
[operator dashboard sign-in](#operator-dashboard-sign-in). Omit
`dashboardLogin` for installation reads alone.

```json
{
  "githubAppSetup": {
    "organization": "example",
    "organizationId": 456,
    "operatorUserId": "123",
    "teamId": "operator-example",
    "dashboardLogin": true
  }
}
```

1. With dashboard login enabled and no separate OAuth App, open the HTTPS
   portal while signed out. Choose **Set up with GitHub**. Check the
   organization name. This requires no LayerCache password. For installation
   reads alone, sign in as the configured operator and open **Account & team
   → GitHub App & LayerFleet → Register on GitHub**.
2. On GitHub, confirm **Any account** visibility. This allows other
   organizations and individual accounts to install the App. The requested
   repository permissions are read-only Actions, Contents and Pull requests
   plus GitHub's automatic Metadata read. There are no event subscriptions.
3. Choose **Create GitHub App**. Stay in the same browser. With dashboard
   login enabled, authorize this same App with the original GitHub account.
   LayerCache verifies the identity and current imported team admin role
   before saving the App and opening team settings. No installation, pasted
   code or credential transfer is needed.

The [manifest flow](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest)
starts with a same-origin JSON POST. A random single-use state binds the
GitHub return to a secure browser cookie for ten minutes. The signed-in
settings route additionally checks the session and CSRF token. With GitHub
sign-in enabled, both entry points require the same GitHub identity check.
Keep query strings for `/auth/github-app/` and `/auth/callback` out of logs.

After manifest conversion the portal holds up to 16 pending Apps in memory.
Return to the same portal instance within ten minutes and choose **Finish
GitHub sign-in** to retry authorization without creating another App. A
different browser cannot claim a pending registration. Expiration or a
restart discards pending credentials. If GitHub already created the App,
check the organization's App list before starting over. LayerCache cannot
recover an expired conversion or remove a GitHub App.

The server checks the organization ID, login, homepage, permissions and
events before saving the App ID, slug and key as one authenticated encrypted
record in `lc_portal_app`. When dashboard login is enabled at registration,
the same encrypted record holds the OAuth client ID and secret. The portal
discards the webhook secret.
The record uses the existing portal encryption key with separate associated
data bound to origin and organization. Keep the protected session key and a
consistent database backup available for recovery. Changing the key or
organization without migrating this record prevents startup. Leave
`githubAppSetup` configured on restart. A saved record disables registration
and cannot be replaced from the dashboard. If GitHub created an App but the
callback failed, check the organization's App list before creating another.

For an existing App, use `githubApp` instead of `githubAppSetup`, with numeric
`id`, `slug` and an absolute `privateKeyFile`. The unencrypted RSA PEM must
be an owner-only regular file with one link, owned by the service user,
at least 2048 bits and at most 32 KiB. Restart after rotation. The server
never uses a developer CLI session or workflow credential for App reads.

## Operator dashboard sign-in

Set `githubAppSetup.dashboardLogin` to `true` **before** registering the
App. The manifest adds `https://YOUR_HOST/auth/callback` separately from
the registration return URL. Installation does not request user authorization.
After setup, choose **Continue with GitHub** to return to the existing team.
An optional password account remains available under **Sign in with a password**.
Keep an alternative sign-in method configured before disabling App login.

The [GitHub App web flow](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)
uses single-use state, S256 PKCE and no OAuth scopes. GitHub receives the
client ID on the authorization redirect. Only the server exchanges the
code with the client secret. It uses the user token once to verify GitHub
identity, then discards it. Sign-in requires the configured owner's numeric
ID and login plus live imported team membership. Sessions only see that
team's configured projects within the current role. They cannot create
teams, add projects, change enrollment or change the password.

To turn off App login, set `githubAppSetup.dashboardLogin` to `false` and
restart the portal. This hides the option and rejects App login sessions
while disabled. Password sign-in, installation reads and check observation
continue. Re-enable with `true` and restart. Keep the encrypted registration
record intact. Registrations without stored client credentials keep providing
installation reads and do not offer dashboard sign-in.

The public `githubAppLogin` flag reports browser readiness. The separate
`githubClientId` remains reserved for the existing OAuth App and CLI device
flow. An explicitly configured OAuth App retains precedence. The dashboard
App provider requires GitHub's standard authorization, token and API origins.

## Connect or disconnect a project

Open **Install or configure on GitHub**. Pick the repository owner. Prefer
**Only select repositories** to limit the installation itself. An existing
**All repositories** installation can also serve individual projects.
Return to the team page and select **Verify & connect** for each intended
project. Installation alone never connects a project or enables builds.
A personal GitHub owner can install for a repository connected to a Team
Cache. Personal Cache and Public Cache are outside this flow.

LayerCache always requests a read-only token for one numeric repository ID.
GitHub must confirm a selected grant for exactly that repository and owner.
Missing scope information, extra repositories or an all-repositories token
block access. If the grant cannot be verified, open the repository owner's
**Settings → GitHub Apps**, configure the existing installation, select
the intended repositories and retry **Verify & connect**.

Two teams can connect the same repository independently. Each project has
its own settings, grant revision and cache namespace.

The portal verifies the signed-in administrator's numeric GitHub ID and
login against current repository admin permission. Password sessions remain
restricted to that owner's configured imported projects, even when the
same user has other teams via OAuth. Repository name, numeric repository
and account IDs, installation and App must match. An installation
with additional permissions, redirects,
suspension or an inaccessible repository prevent new reads. Mark a known
transfer with `"repositoryMoved": true` on its `operatorProjects` entry
to block App access pending separate identity reconciliation. This leaves
the native project binding unchanged.

**Verify access** checks the live installation. The linked status records
the saved mapping. **Disconnect** works during GitHub outages and locally
revokes both build grants and the [App check reader](ci-optimization/check-attestations.md).
It does not uninstall the App from other projects. GitHub revocation blocks
new grants on the next verification. Previously issued build grants expire
within 15 minutes. Disconnect locally for immediate denial of
subsequent requests. In-flight transfers may finish.

## Optional LayerFleet build access

Leave `layerFleet` absent until both control planes agree on the exact
project and a dedicated random service credential. Store its value only
on the Fleet server. Configure the lowercase SHA-256 digest on LayerCache.

```json
{
  "layerFleet": {
    "credentialSha256": "<64 lowercase hex characters>",
    "pairings": [{
      "teamId": "operator-example",
      "project": "github.com/example/app",
      "repositoryId": "789",
      "fleetProjectId": "mobile"
    }]
  }
}
```

A verified connection and matching operator pairing make Xcode and Gradle
available automatically. This includes projects connected before pairing.
The former Xcode and Gradle switches no longer control access. Review
existing pairings before upgrading. Disconnect any repository that should
lose App access, or remove its pairing to keep only check reads. A saved
Fleet project pin must still match. To change it, disconnect the repository
and verify the new connection.

Fleet must authorize
the creator and active build, verify a clean materialized source, restrict
publication to trusted builds and fall back to a normal build on denial or
timeout. The grant endpoint checks the active connection, pairing, GitHub commit
and tree. It cannot verify the worker's local checkout or lease.

Operators can inspect `layerfleet_grant` in the portal log. Each sample
shows the response status, decision, total elapsed milliseconds and time
spent opening the GitHub App installation and verifying the commit.
Integration and mode appear only after authentication and request validation.
The log excludes credentials, repository names, build IDs, keys and Git
coordinates. A zero timing can mean a skipped phase or less than 1 ms.

- `service_auth` and `request` stop before project lookup.
- `pairing` covers the connection and repository checks. `installation`
  and `commit` distinguish the two GitHub checks.
- `native_key`, `project`, `connection_changed` and `mint` identify failures
  while producing the scoped grant.
- `issued` means the portal minted the grant. Confirm consumption and
  publication independently using Fleet and the project store.

The portal samples up to 64 authenticated requests and one authentication
failure per minute. A full background queue drops samples. Absence of a
line cannot prove Fleet skipped the request.

Fleet calls `POST /v1/layerfleet/grants` with its service Bearer and JSON
fields `project`, `fleetProjectId`, `repositoryId`, `repository`, `commit`,
`tree`, `buildId`, `integration`, `compatibility` and `mode` (`read` or
`write`, which includes read). Commit and tree are full lower-case Git IDs.
The version 1 response includes the HTTPS origin in `endpoint`, project,
integration, compatibility, mode, a short-lived `token` and UTC `expiresAt`.
Never send the service credential to a build or log grant bodies.

- `xcode` uses `xcr-derived-data-v1` and a request `key` of
  `xcr-derived-v1/<64 lowercase hex>`. Use the returned `nativeKey` at
  `/v8/artifacts/{nativeKey}` with the grant Bearer for HEAD, GET or PUT.
  Fleet downloads always pass through the gateway, even when direct
  transfers or Turbo redirects are enabled for other clients.
  Check content length and `x-layercache-digest` before using the archive.
- `gradle` omits `key` and uses `layerfleet-gradle-v1-<64 lowercase hex>`.
  Supply the grant as the Basic password for username `layercache` at
  `/v1/gradle-cache/{hash}` for GET or PUT. The grant covers that project's
  compatibility namespace.

Each connection has a fresh revision. New requests must match it. Neither build path grants administrative or retained artifact
access. Required handoffs still use retained artifacts.

## Evidence

[Operator registration tests](../internal/portal/registration_test.go)
exercise the password session, state replay, wrong organization, encrypted
reload, moved identity and selected personal installation. [Gateway
tests](../internal/portal/integrations_test.go) cover native read/write
round trips and disconnect. [Planner tests](../internal/attest/batch_test.go)
check one installation session per simultaneous batch. [Browser
tests](../qa/cloud/project-ux.ts) submit a synthetic manifest to a local
fixture. These checks do not register an App or establish live hit rates.

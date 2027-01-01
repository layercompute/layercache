# Layer Cache

Layer Cache describes how engineers reuse build artifacts across machines and trust boundaries.

It also describes reuse of recorded model responses and successful agent actions
under complete input identities, while current runtime checks remain distinct.

## Language

**Standalone cache**:
An open-source cache operated without a Layer Cache account, using the user's
own storage and explicitly configured user-managed remote cache hosts. Internal
storage, removable SSDs and manual self-hosted SSH cache access remain free OSS.
A Local Cache supports one enrolled removable volume beside its internal
filesystem and one private remote per configuration. An SSH peer workflow and
broader placement are [planned](docs/personal-storage-design.md).
_Avoid_: Free Team Cache, account-required Local Cache

**Cloud account**:
A signed-up identity that authorizes managed collaboration, cache-host coordination and hosted storage through scoped credentials.
_Avoid_: Local daemon identity, storage tier

**Cache host**:
A machine supplying cache storage. Managed cache hosts are enrolled under a Cloud account and retain their projects' access boundaries.
_Avoid_: Team when describing a machine, build runner when describing storage

**Hosted storage**:
Cache capacity operated by Layer Cache for an authorized Cloud account. Hosting is separate from Personal, Team and Public visibility.
_Avoid_: Cloud visibility tier, Public Cache when describing hosting

**Hosted storage pool**:
A named destination for persistent hosted cache bytes. Projects keep their assigned pool when the service restarts; sharing a pool does not grant access to another project's artifacts.
_Avoid_: Visibility tier, local filesystem pool

**Storage plan**:
An operator-assigned entitlement defining hosted capacity and project limits. A plan grants storage, not access to another owner's or team's cache.
_Avoid_: Visibility tier, payment receipt

**Project allocation**:
The portion of a storage plan's capacity reserved for one project's cache. Allocated capacity differs from bytes currently stored or billed.
_Avoid_: Current usage, reclaimed storage

**Local Cache**:
A bounded cache coordinated on one machine that stores reusable artifacts from
authorized visibility tiers. Its storage locations can span internal and enrolled removable filesystems without changing artifact authority.
_Avoid_: Local Store, local tier

**Storage location**:
An explicitly configured place for authorized cache bytes, such as an internal
filesystem, removable SSD or authenticated remote cache host. Location does not
determine Personal, Team or Public access and does not establish retention.
_Avoid_: Visibility tier, backup

**Materialization**:
An owned filesystem view produced from a verified immutable artifact. Read-only
shared paths need a consumer-lifetime lease; writable views need isolated
inodes through a qualified native CoW clone or an ordinary accounted copy.
_Avoid_: Hardlinked writable output, retained artifact

**Personal Cache**:
A private cache owned by one stable user identity and reusable across that user's machines and authorized CI.
_Avoid_: Local Cache when describing access scope, personal team

**Team**:
A group of engineers sharing project access through administrator, writer, and reader roles.
An organization can use one or more teams.
_Avoid_: tenant

**Project**:
A repository-backed boundary for cache artifacts and build activity within Personal Cache or Team Cache. The same repository can belong to distinct projects without sharing their artifacts.
_Avoid_: Workspace, cache namespace

**Repository connection**:
A team's verified GitHub App installation for one cache project and repository identity. Reconnecting creates a new revision, even for the same installation.

**Fleet pairing**:
An operator-approved mapping from one LayerFleet project to one cache project, team and GitHub repository ID. A pairing alone does not grant a build access.

**Artifact**:
Immutable bytes identified by their digest. Several cache entries can refer to the same artifact.

**Cache entry**:
The association between a native cache key in its full project and compatibility context and an artifact.
_Avoid_: Artifact when referring to the lookup key

**Entry pin**:
One owner's claim to keep an exact cache entry available. A read lease protects bytes temporarily while a consumer reads them.

**Upload reservation**:
A temporary claim on an Actions cache key while a writer uploads byte ranges. Committing the reservation publishes a cache entry.

**Team Cache**:
A private cache shared by engineers and CI within one team.
_Avoid_: Project Cache, team store, team tier

**Public Cache**:
A globally readable cache containing artifacts produced only by Public Builds.
_Avoid_: Global Cache, global tier, public store

**Full build context**:
The source, dependencies, toolchain, configuration and environment declared by the native build system as inputs to a task. Personal Cache and Team Cache reuse outputs for that complete input identity.
_Avoid_: Commit-only cache identity, cached commit check

**Public Build**:
A Layer Cache-controlled build whose outputs may be published to the Public Cache. Engineers may request a Public Build but cannot publish its artifacts themselves.
_Avoid_: Global Build, public build service

**Local Build**:
A build executed on an engineer's machine.
_Avoid_: Local run

**Workspace**:
A short-lived repository checkout and execution environment, including a Git worktree or disposable VM. A Workspace may disappear while its reusable artifacts remain cached.
_Avoid_: Agent box, runner when it is not specifically a CI runner

**Client installation**:
A persistent user's Layer Cache client identity shared across that user's projects and workspaces. Separate installations can occupy the same physical machine, and copied installation state does not prove distinct or identical hardware.
_Avoid_: Physical host, workspace identity

**CI execution**:
One authenticated CI job attempt. Its orchestration identity is distinct from the provider supplying compute and from any underlying physical machine.
_Avoid_: Unique physical runner, client installation

**Resource observation**:
A client's bounded report of the CPU, memory and filesystems visible to one execution at a stated time. Verified execution authority does not attest to the reported hardware or establish cache activity.
_Avoid_: Provider invoice, machine health check

**Snapshot grant**:
An operator-issued authorization to read private cache snapshots, or to publish them from a trusted build, within one project, toolchain profile and snapshot namespace. A shared grant does not attest to the identity or source of the build using it.
_Avoid_: Apple workload identity, project administrator token, retained publication guarantee

**Snapshot generation**:
One immutable version of a closed cache directory. A consumer names its generation explicitly; restoring it does not establish that the cache contains every output needed by a later build.
_Avoid_: Latest cache, complete build result, retained handoff

**Source fingerprint**:
A digest of the declared repository source, including the Git revision and tree and any separately transferred submodule or Git LFS content. A source receipt can report it alongside the checkout commit used to build.
_Avoid_: Bundle key, compatibility profile

**Compiler snapshot fingerprint**:
The compatibility identity of an immutable compiler store for an authorized build context. It includes the source and build configuration that qualify the snapshot for exact replay.
_Avoid_: Artifact digest, native compiler action key

**Transparent Cache**:
An integration that redirects an existing tool's cache protocol to Layer Cache without changing the workload definition.
_Avoid_: Automatic cache, invisible cache

**Recorded model response**:
A completed model result retained for one exact generation context and sample identity. Reusing it is recorded inference, rather than a new observation of the current model.
_Avoid_: Fresh model result, cached eval pass

**Generation context**:
The complete model, provider, request, tools, observations and sampling context that identifies a model invocation within an authorized project.
_Avoid_: Prompt-only identity, model-name-only identity

**Agent action replay**:
Executing previously recorded agent actions against a current application and checking its current assertions. The recording is reusable work, not a retained verdict that the application still passes.
_Avoid_: Cached E2E pass, skipping runtime assertions

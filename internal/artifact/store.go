package artifact

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/layercache/layercache/internal/retention"
	"github.com/layercache/layercache/internal/sqlitemigrate"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound     = errors.New("cache entry not found")
	ErrConflict     = errors.New("cache entry already contains different bytes")
	ErrCorrupt      = errors.New("artifact digest verification failed")
	ErrQuota        = errors.New("Local Cache quota exceeded")
	ErrPinned       = errors.New("Local Cache entry is pinned")
	ErrMinFreeSpace = minimumFreeSpaceError{}
)

type minimumFreeSpaceError struct{}

func (minimumFreeSpaceError) Error() string {
	return "Local Cache minimum free-space reserve would be violated"
}
func (minimumFreeSpaceError) Unwrap() error { return ErrQuota }

type Key struct {
	Integration   string
	Project       string
	Compatibility string
	Native        string
	Version       string
	Ref           string
}

type Metadata struct {
	DurationMS int64             `json:"durationMs,omitempty"`
	Tag        string            `json:"tag,omitempty"`
	Values     map[string]string `json:"values,omitempty"`
}

type Entry struct {
	Key       Key
	Digest    string
	Size      int64
	Metadata  Metadata
	CreatedAt time.Time
	// Hosted reads distinguish entry replacement from in-place blob repair.
	CloudEntryID      int64  `json:"-"`
	CloudBlobRevision string `json:"-"`
	poolStore         *Store
}

type Stats struct {
	UsageBytes           int64              `json:"usageBytes"`
	MetadataBytes        int64              `json:"metadataBytes"`
	Artifacts            int64              `json:"artifacts"`
	Entries              int64              `json:"entries"`
	StorageByIntegration []IntegrationStats `json:"storageByIntegration"`
}

type Store struct {
	db               *sql.DB
	root             string
	files            *os.Root
	maxBytes         int64
	maxMetadataBytes int64
	minFreeBytes     int64
	evictionPolicy   retention.Policy
	writeMu          sync.RWMutex
	spaceMu          sync.Mutex
	stagingMu        sync.Mutex
	reclaimStaging   func()
	stagingBytes     int64
	uploadBytes      int64
	probeSpace       func(string) (filesystemSpace, error)
	commitTx         func(*sql.Tx) error
	readLeaseOwners  int
	readLeaseEntries int
	readLeaseNow     func() time.Time
}

func validateLimits(maxBytes, minFreeBytes int64) error {
	if maxBytes <= 0 {
		return errors.New("Local Cache maxBytes must be positive")
	}
	if minFreeBytes < 0 {
		return errors.New("Local Cache minFreeBytes cannot be negative")
	}
	return nil
}

// Open initializes a Local Cache. minFreeBytes may raise, but never lower,
// the built-in reserve of 5 GiB or five percent of the filesystem volume.
func Open(ctx context.Context, root string, maxBytes, minFreeBytes int64) (*Store, error) {
	if err := validateLimits(maxBytes, minFreeBytes); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create artifact directory: %w", err)
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	store, err := openStore(ctx, files, root, maxBytes, minFreeBytes, defaultProbeSpace)
	if err != nil {
		files.Close()
	}
	return store, err
}

// The removable store keeps its database on stable storage. All artifact I/O
// is relative to the opened volume, even if the mount path is replaced.
func openStore(ctx context.Context, files *os.Root, metadataDir string, maxBytes, minFreeBytes int64, probe func(string) (filesystemSpace, error)) (*Store, error) {
	if err := validateLimits(maxBytes, minFreeBytes); err != nil {
		return nil, err
	}
	for _, dir := range []string{"blobs/sha256", "staging"} {
		if err := files.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create artifact directory %s: %w", dir, err)
		}
	}
	metadataURL := &url.URL{Scheme: "file", Path: filepath.Join(metadataDir, "metadata.db")}
	query := metadataURL.Query()
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "foreign_keys(1)")
	metadataURL.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", metadataURL.String())
	if err != nil {
		return nil, fmt.Errorf("open Local Cache metadata: %w", err)
	}
	db.SetMaxOpenConns(8)
	for _, statement := range []string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE IF NOT EXISTS artifacts (
			digest TEXT PRIMARY KEY,
			size INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			last_accessed_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS artifact_access (
			digest TEXT PRIMARY KEY REFERENCES artifacts(digest) ON DELETE CASCADE,
			read_count INTEGER NOT NULL CHECK (read_count BETWEEN 0 AND 32)
		)`,
		`CREATE TABLE IF NOT EXISTS cache_entries (
			integration TEXT NOT NULL,
			project TEXT NOT NULL,
			compatibility TEXT NOT NULL,
			native_key TEXT NOT NULL,
			version TEXT NOT NULL,
			ref_scope TEXT NOT NULL,
			digest TEXT NOT NULL REFERENCES artifacts(digest),
			size INTEGER NOT NULL,
			metadata_json BLOB NOT NULL,
			created_at INTEGER NOT NULL,
			last_accessed_at INTEGER NOT NULL,
			PRIMARY KEY (integration, project, compatibility, native_key, version, ref_scope)
		)`,
		`CREATE INDEX IF NOT EXISTS cache_entries_lru ON cache_entries(last_accessed_at)`,
		// Reuse a covering digest lookup across statistics polls and digest-based
		// cleanup. Otherwise SQLite builds an automatic join index for each read.
		`CREATE INDEX IF NOT EXISTS cache_entries_digest ON cache_entries(digest, integration)`,
		`CREATE TABLE IF NOT EXISTS cache_entry_pins (
			namespace TEXT NOT NULL,
			owner TEXT NOT NULL,
			integration TEXT NOT NULL,
			project TEXT NOT NULL,
			compatibility TEXT NOT NULL,
			native_key TEXT NOT NULL,
			version TEXT NOT NULL,
			ref_scope TEXT NOT NULL,
			digest TEXT NOT NULL,
			size INTEGER NOT NULL,
			PRIMARY KEY (namespace, owner),
			FOREIGN KEY (integration, project, compatibility, native_key, version, ref_scope)
				REFERENCES cache_entries(integration, project, compatibility, native_key, version, ref_scope)
				ON DELETE RESTRICT
		)`,
		`CREATE INDEX IF NOT EXISTS cache_entry_pins_entry ON cache_entry_pins(
			integration, project, compatibility, native_key, version, ref_scope
		)`,
		`CREATE TABLE IF NOT EXISTS artifact_read_leases (
			namespace TEXT NOT NULL,
			owner TEXT NOT NULL,
			expires_at INTEGER NOT NULL,
			PRIMARY KEY (namespace, owner)
		)`,
		`CREATE INDEX IF NOT EXISTS artifact_read_leases_expiry ON artifact_read_leases(expires_at)`,
		`CREATE TABLE IF NOT EXISTS artifact_read_lease_entries (
			namespace TEXT NOT NULL,
			owner TEXT NOT NULL,
			digest TEXT NOT NULL REFERENCES artifacts(digest) ON DELETE CASCADE,
			PRIMARY KEY (namespace, owner, digest),
			FOREIGN KEY (namespace, owner) REFERENCES artifact_read_leases(namespace, owner) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS artifact_read_lease_entries_digest ON artifact_read_lease_entries(digest)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			db.Close()
			return nil, fmt.Errorf("initialize Local Cache metadata: %w", err)
		}
	}
	if err := sqlitemigrate.Apply(ctx, db, artifactIdentityV1); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeUsage(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize Local Cache usage: %w", err)
	}
	store := &Store{
		db: db, root: files.Name(), files: files, maxBytes: maxBytes, maxMetadataBytes: metadataBudget(maxBytes), minFreeBytes: minFreeBytes,
		probeSpace:      probe,
		commitTx:        func(tx *sql.Tx) error { return tx.Commit() },
		readLeaseOwners: maximumReadLeaseOwners, readLeaseEntries: maximumReadLeaseEntries,
		readLeaseNow: time.Now,
	}
	if err := store.cleanStaging(); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.reconcileBlobs(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (store *Store) Close() error {
	err := store.db.Close()
	if store.files != nil {
		err = errors.Join(err, store.files.Close())
	}
	return err
}

func (store *Store) Put(ctx context.Context, key Key, metadata Metadata, body io.Reader) (Entry, bool, error) {
	return store.put(ctx, key, metadata, body, "")
}

func (store *Store) PutVerified(ctx context.Context, key Key, metadata Metadata, body io.Reader, expectedDigest string) (Entry, bool, error) {
	return store.put(ctx, key, metadata, body, strings.TrimPrefix(expectedDigest, "sha256:"))
}

func (store *Store) put(ctx context.Context, key Key, metadata Metadata, body io.Reader, expectedDigest string) (_ Entry, _ bool, returnErr error) {
	if err := validateKey(key); err != nil {
		return Entry{}, false, err
	}
	if expectedDigest != "" {
		if !isLowerHexName(expectedDigest, sha256.Size*2) {
			return Entry{}, false, ErrCorrupt
		}
		var existingDigest string
		err := store.db.QueryRowContext(ctx, selectEntryDigest, keyArgs(key)...).Scan(&existingDigest)
		if err == nil && existingDigest != expectedDigest {
			return Entry{}, false, ErrConflict
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Entry{}, false, fmt.Errorf("check existing entry: %w", err)
		}
	}
	lease := store.beginArtifactStaging()
	defer lease.Release()
	tmpPath := filepath.Join("staging", "artifact-"+rand.Text())
	tmp, err := store.files.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Entry{}, false, fmt.Errorf("stage artifact: %w", err)
	}
	defer store.files.Remove(tmpPath)
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(store.spaceCheckedWriter(ctx, tmp, lease), hash), body)
	if err != nil {
		tmp.Close()
		return Entry{}, false, fmt.Errorf("receive artifact: %w", err)
	}
	if err := store.syncStaged(ctx, tmp); err != nil {
		tmp.Close()
		return Entry{}, false, fmt.Errorf("sync staged artifact: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return Entry{}, false, fmt.Errorf("close staged artifact: %w", err)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if expectedDigest != "" && digest != expectedDigest {
		return Entry{}, false, ErrCorrupt
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return Entry{}, false, fmt.Errorf("encode artifact metadata: %w", err)
	}
	if len(metadataJSON) > 64<<10 {
		return Entry{}, false, errors.New("artifact metadata exceeds 64 KiB")
	}
	now := time.Now().UTC()
	entry := Entry{Key: key, Digest: digest, Size: size, Metadata: metadata, CreatedAt: now}

	store.writeMu.Lock()
	defer store.writeMu.Unlock()

	var existingDigest string
	err = store.db.QueryRowContext(ctx, selectEntryDigest, keyArgs(key)...).Scan(&existingDigest)
	if err == nil {
		if existingDigest != digest {
			return Entry{}, false, ErrConflict
		}
		existing, openErr := store.entry(ctx, key, false)
		if openErr != nil {
			return Entry{}, false, openErr
		}
		if existing.Size != size {
			return Entry{}, false, ErrCorrupt
		}
		if _, err := store.ensureCanonicalBlob(tmpPath, digest, size); err != nil {
			return Entry{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Entry{}, false, fmt.Errorf("check existing entry: %w", err)
	}
	entryMetadataBytes := estimatedEntryMetadataBytes(key, metadataJSON)
	if err := store.evictMetadataToFit(ctx, entryMetadataBytes); err != nil {
		return Entry{}, false, err
	}

	var artifactExists int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM artifacts WHERE digest = ?`, digest).Scan(&artifactExists); err != nil {
		return Entry{}, false, fmt.Errorf("check artifact: %w", err)
	}
	var newBlob bool
	metadataCommitted := false
	defer func() {
		if !newBlob || metadataCommitted {
			return
		}
		if err := store.removeBlobIfUnreferenced(digest); err != nil {
			returnErr = errors.Join(returnErr, err)
		}
	}()
	if artifactExists == 0 {
		if size > store.maxBytes {
			return Entry{}, false, ErrQuota
		}
		usage, err := store.Usage(ctx)
		if err != nil {
			return Entry{}, false, err
		}
		if usage+size > store.maxBytes {
			if err := store.evictTo(ctx, store.maxBytes-size); err != nil {
				return Entry{}, false, err
			}
		}
		newBlob, err = store.ensureCanonicalBlob(tmpPath, digest, size)
		if err != nil {
			return Entry{}, false, err
		}
	} else {
		// A metadata row is not proof that the canonical file is still healthy.
		// Verify it against this complete staged copy and repair missing or
		// corrupted bytes before another logical entry starts referencing it.
		if _, err := store.ensureCanonicalBlob(tmpPath, digest, size); err != nil {
			return Entry{}, false, err
		}
	}

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, false, fmt.Errorf("begin artifact commit: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO artifacts(digest, size, created_at, last_accessed_at) VALUES(?, ?, ?, ?)`,
		digest, size, now.UnixNano(), now.UnixNano(),
	); err != nil {
		return Entry{}, false, fmt.Errorf("record artifact: %w", err)
	}
	result, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO cache_entries(
			integration, project, compatibility, native_key, version, ref_scope,
			digest, size, metadata_json, created_at, last_accessed_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		key.Integration, key.Project, key.Compatibility, key.Native, key.Version, key.Ref,
		digest, size, metadataJSON, now.UnixNano(), now.UnixNano(),
	)
	if err != nil {
		return Entry{}, false, fmt.Errorf("record cache entry: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return Entry{}, false, fmt.Errorf("inspect cache commit: %w", err)
	}
	if rows != 1 {
		var winner string
		if err := tx.QueryRowContext(ctx, selectEntryDigest, keyArgs(key)...).Scan(&winner); err != nil {
			return Entry{}, false, fmt.Errorf("read cache winner: %w", err)
		}
		if winner != digest {
			return Entry{}, false, ErrConflict
		}
	}
	if err := store.commitTx(tx); err != nil {
		return Entry{}, false, fmt.Errorf("commit cache entry: %w", err)
	}
	metadataCommitted = true
	return entry, rows == 1, nil
}

func (store *Store) Get(ctx context.Context, key Key) (Entry, io.ReadCloser, error) {
	// Eviction must not remove the selected blob between the metadata lookup and
	// opening it. Once the descriptor is open, supported hosts retain its inode
	// for the active reader even if a later collection unlinks the path.
	store.writeMu.RLock()
	defer store.writeMu.RUnlock()
	entry, err := store.entry(ctx, key, true)
	if err != nil {
		return Entry{}, nil, err
	}
	file, err := store.files.Open(blobName(entry.Digest))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Entry{}, nil, ErrCorrupt
		}
		return Entry{}, nil, fmt.Errorf("open artifact: %w", err)
	}
	if err := verifyFile(file, entry.Digest, entry.Size); err != nil {
		file.Close()
		return Entry{}, nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return Entry{}, nil, fmt.Errorf("rewind artifact: %w", err)
	}
	// HEAD probes and corrupt reads do not count as reusable work. Counter
	// failure is best effort and must not turn a verified cache read into a miss.
	_, _ = store.db.ExecContext(ctx, `INSERT INTO artifact_access(digest, read_count) VALUES(?, 1)
		ON CONFLICT(digest) DO UPDATE SET read_count = MIN(read_count + 1, 32)`, entry.Digest)
	return entry, file, nil
}

func (store *Store) Head(ctx context.Context, key Key) (Entry, error) {
	return store.entry(ctx, key, true)
}

func (store *Store) Usage(ctx context.Context) (int64, error) {
	var usage int64
	if err := store.db.QueryRowContext(ctx, `SELECT blob_bytes FROM artifact_usage WHERE id = 1`).Scan(&usage); err != nil {
		return 0, fmt.Errorf("read Local Cache usage: %w", err)
	}
	return usage, nil
}

func (store *Store) Stats(ctx context.Context) (Stats, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Stats{}, fmt.Errorf("begin artifact statistics snapshot: %w", err)
	}
	defer tx.Rollback()
	stats, err := readArtifactStats(ctx, tx)
	if err != nil {
		return Stats{}, err
	}
	metadataBytes, err := readMetadataUsage(ctx, tx)
	if err != nil {
		return Stats{}, err
	}
	stats.MetadataBytes = metadataBytes
	if err := tx.Commit(); err != nil {
		return Stats{}, fmt.Errorf("finish artifact statistics snapshot: %w", err)
	}
	return stats, nil
}

func (store *Store) evictMetadataToFit(ctx context.Context, incoming int64) error {
	if incoming > store.maxMetadataBytes {
		return ErrQuota
	}
	for {
		usage, err := store.metadataUsage(ctx)
		if err != nil {
			return err
		}
		if usage+incoming <= store.maxMetadataBytes {
			return nil
		}
		removed, err := store.evictOldest(ctx, nil)
		if err != nil {
			return err
		}
		if !removed {
			return ErrQuota
		}
	}
}

func (store *Store) evictBlob(ctx context.Context) (bool, error) {
	if store.evictionPolicy == retention.Impact {
		return store.evictImpact(ctx)
	}
	return store.evictOldest(ctx, nil)
}

func (store *Store) metadataUsage(ctx context.Context) (int64, error) {
	return readMetadataUsage(ctx, store.db)
}

func readMetadataUsage(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int64, error) {
	var usage int64
	err := query.QueryRowContext(ctx, `SELECT metadata_bytes FROM artifact_usage WHERE id = 1`).Scan(&usage)
	if err != nil {
		return 0, fmt.Errorf("read Local Cache metadata usage: %w", err)
	}
	return usage, nil
}

func metadataBudget(maxBytes int64) int64 {
	budget := maxBytes / 100
	if budget < 1<<20 {
		budget = 1 << 20
	}
	if budget > 256<<20 {
		budget = 256 << 20
	}
	return budget
}

func estimatedEntryMetadataBytes(key Key, metadataJSON []byte) int64 {
	return int64(len(key.Integration) + len(key.Project) + len(key.Compatibility) + len(key.Native) +
		len(key.Version) + len(key.Ref) + sha256.Size*2 + len(metadataJSON) + 160)
}

func (store *Store) Delete(ctx context.Context, key Key) error {
	store.writeMu.Lock()
	defer store.writeMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cache entry deletion: %w", err)
	}
	defer tx.Rollback()
	var digest string
	if err := tx.QueryRowContext(ctx, selectEntryDigest, keyArgs(key)...).Scan(&digest); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("read cache entry for deletion: %w", err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM cache_entries AS entry
		WHERE integration = ? AND project = ? AND compatibility = ? AND native_key = ? AND version = ? AND ref_scope = ?
		AND NOT EXISTS (
			SELECT 1 FROM cache_entry_pins AS pin
			WHERE pin.integration = entry.integration AND pin.project = entry.project
				AND pin.compatibility = entry.compatibility AND pin.native_key = entry.native_key
				AND pin.version = entry.version AND pin.ref_scope = entry.ref_scope
		)
		AND NOT EXISTS (
			SELECT 1 FROM artifact_read_lease_entries AS held
			JOIN artifact_read_leases AS lease USING(namespace, owner)
			WHERE held.digest = entry.digest AND lease.expires_at > ?
		)`, append(keyArgs(key), store.readLeaseNow().UnixNano())...)
	if err != nil {
		return fmt.Errorf("delete cache entry: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("confirm cache entry deletion: %w", err)
	}
	if deleted == 0 {
		return ErrPinned
	}
	result, err = tx.ExecContext(ctx, `DELETE FROM artifacts WHERE digest = ?
		AND NOT EXISTS (SELECT 1 FROM cache_entries WHERE digest = ?)`, digest, digest)
	if err != nil {
		return fmt.Errorf("release unreferenced artifact: %w", err)
	}
	removedArtifact, _ := result.RowsAffected()
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cache entry deletion: %w", err)
	}
	if removedArtifact == 1 {
		if err := store.files.Remove(blobName(digest)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("delete unreferenced artifact bytes: %w", err)
		}
	}
	return nil
}

func (store *Store) GC(ctx context.Context, targetBytes int64) error {
	if targetBytes < 0 {
		return errors.New("garbage collection target cannot be negative")
	}
	store.writeMu.Lock()
	defer store.writeMu.Unlock()
	return store.evictTo(ctx, targetBytes)
}

func (store *Store) evictTo(ctx context.Context, targetBytes int64) error {
	for {
		usage, err := store.Usage(ctx)
		if err != nil {
			return err
		}
		if usage <= targetBytes {
			return nil
		}
		removed, err := store.evictBlob(ctx)
		if err != nil {
			return err
		}
		if !removed {
			return ErrQuota
		}
	}
}

func (store *Store) evictOldest(ctx context.Context, protected *Key) (bool, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// Take SQLite's writer lock before selecting a victim. A second Store can
	// otherwise admit a read lease after our selection but before deletion.
	if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_read_leases WHERE expires_at <= ?`, store.readLeaseNow().UnixNano()); err != nil {
		return false, err
	}
	var key Key
	var digest string
	query := `SELECT entry.integration, entry.project, entry.compatibility, entry.native_key, entry.version, entry.ref_scope, entry.digest
		FROM cache_entries AS entry
		WHERE NOT EXISTS (
			SELECT 1 FROM cache_entry_pins AS pin
			WHERE pin.integration = entry.integration
				AND pin.project = entry.project
				AND pin.compatibility = entry.compatibility
				AND pin.native_key = entry.native_key
				AND pin.version = entry.version
				AND pin.ref_scope = entry.ref_scope
		)
		AND NOT EXISTS (
			SELECT 1 FROM artifact_read_lease_entries AS held
			JOIN artifact_read_leases AS lease USING(namespace, owner)
			WHERE held.digest = entry.digest AND lease.expires_at > ?
		)`
	args := []any{store.readLeaseNow().UnixNano()}
	if protected != nil {
		query += ` AND NOT (entry.integration = ? AND entry.project = ? AND entry.compatibility = ? AND entry.native_key = ? AND entry.version = ? AND entry.ref_scope = ?)`
		args = append(args, keyArgs(*protected)...)
	}
	query += ` ORDER BY entry.last_accessed_at ASC, entry.created_at ASC LIMIT 1`
	err = tx.QueryRowContext(ctx, query, args...).
		Scan(&key.Integration, &key.Project, &key.Compatibility, &key.Native, &key.Version, &key.Ref, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("select Local Cache eviction victim: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM cache_entries
			WHERE integration = ? AND project = ? AND compatibility = ? AND native_key = ? AND version = ? AND ref_scope = ?`, keyArgs(key)...); err != nil {
		tx.Rollback()
		return false, fmt.Errorf("evict Local Cache entry: %w", err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM artifacts WHERE digest = ?
			AND NOT EXISTS (SELECT 1 FROM cache_entries WHERE digest = ?)`, digest, digest)
	if err != nil {
		tx.Rollback()
		return false, fmt.Errorf("release evicted Local Cache artifact: %w", err)
	}
	removedArtifact, _ := result.RowsAffected()
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if removedArtifact == 1 {
		if err := store.files.Remove(blobName(digest)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("delete evicted Local Cache bytes: %w", err)
		}
	}
	return true, nil
}

func (store *Store) entry(ctx context.Context, key Key, touch bool) (Entry, error) {
	var entry Entry
	entry.Key = key
	var metadataJSON []byte
	var createdAt int64
	err := store.db.QueryRowContext(ctx, `SELECT digest, size, metadata_json, created_at
		FROM cache_entries
		WHERE integration = ? AND project = ? AND compatibility = ? AND native_key = ? AND version = ? AND ref_scope = ?`, keyArgs(key)...).
		Scan(&entry.Digest, &entry.Size, &metadataJSON, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, fmt.Errorf("read cache entry: %w", err)
	}
	if !isLowerHexName(entry.Digest, sha256.Size*2) || entry.Size < 0 {
		return Entry{}, ErrCorrupt
	}
	if err := json.Unmarshal(metadataJSON, &entry.Metadata); err != nil {
		return Entry{}, fmt.Errorf("decode cache metadata: %w", err)
	}
	entry.CreatedAt = time.Unix(0, createdAt).UTC()
	if touch {
		now := time.Now().UTC().UnixNano()
		_, _ = store.db.ExecContext(ctx, `UPDATE cache_entries SET last_accessed_at = ?
			WHERE integration = ? AND project = ? AND compatibility = ? AND native_key = ? AND version = ? AND ref_scope = ?`, append([]any{now}, keyArgs(key)...)...)
		_, _ = store.db.ExecContext(ctx, `UPDATE artifacts SET last_accessed_at = ? WHERE digest = ?`, now, entry.Digest)
	}
	return entry, nil
}

func (store *Store) ensureCanonicalBlob(stagedPath, digest string, size int64) (bool, error) {
	target := blobName(digest)
	if err := store.files.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return false, fmt.Errorf("create blob directory: %w", err)
	}
	info, err := store.files.Lstat(target)
	if err == nil && info.Mode().IsRegular() {
		file, openErr := store.files.Open(target)
		if openErr != nil {
			return false, fmt.Errorf("open canonical artifact for verification: %w", openErr)
		}
		verifyErr := verifyFile(file, digest, size)
		closeErr := file.Close()
		if verifyErr == nil {
			if closeErr != nil {
				return false, fmt.Errorf("close canonical artifact after verification: %w", closeErr)
			}
			return false, nil
		}
		if !errors.Is(verifyErr, ErrCorrupt) {
			return false, verifyErr
		}
	} else if err == nil && info.IsDir() {
		return false, errors.New("canonical artifact path is a directory")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("inspect canonical artifact: %w", err)
	}
	if err := store.files.Rename(stagedPath, target); err != nil {
		return false, fmt.Errorf("commit artifact bytes: %w", err)
	}
	return true, nil
}

func (store *Store) blobPath(digest string) string {
	return filepath.Join(store.root, blobName(digest))
}

func blobName(digest string) string {
	return filepath.Join("blobs", "sha256", digest[:2], digest[2:])
}

func (store *Store) removeBlobIfUnreferenced(digest string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var referenced int
	if err := store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM artifacts WHERE digest = ?)`, digest).Scan(&referenced); err != nil {
		return fmt.Errorf("check blob reference after failed metadata commit: %w", err)
	}
	if referenced != 0 {
		return nil
	}
	if err := store.files.Remove(blobName(digest)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove blob after failed metadata commit: %w", err)
	}
	return nil
}

func (store *Store) cleanStaging() error {
	entries, err := fs.ReadDir(store.files.FS(), "staging")
	if err != nil {
		return fmt.Errorf("read staging directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := store.files.Remove(filepath.Join("staging", entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove abandoned staged artifact: %w", err)
		}
	}
	return nil
}

func (store *Store) reconcileBlobs(ctx context.Context) error {
	referenced := make(map[string]struct{})
	rows, err := store.db.QueryContext(ctx, `SELECT digest, size FROM artifacts`)
	if err != nil {
		return fmt.Errorf("read referenced artifact digests: %w", err)
	}
	for rows.Next() {
		var digest string
		var size int64
		if err := rows.Scan(&digest, &size); err != nil {
			rows.Close()
			return fmt.Errorf("scan referenced artifact digest: %w", err)
		}
		if !isLowerHexName(digest, sha256.Size*2) || size < 0 {
			rows.Close()
			return errors.New("Local Cache metadata contains an invalid artifact identity")
		}
		referenced[digest] = struct{}{}
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close referenced artifact digests: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate referenced artifact digests: %w", err)
	}

	root := filepath.Join("blobs", "sha256")
	shards, err := fs.ReadDir(store.files.FS(), root)
	if err != nil {
		return fmt.Errorf("read blob directory: %w", err)
	}
	for _, shard := range shards {
		if !shard.IsDir() || !isLowerHexName(shard.Name(), 2) {
			continue
		}
		shardPath := filepath.Join(root, shard.Name())
		// ReadDir on a file opened in os.Root eagerly stats every entry on
		// Unix. Only potential orphans need inspection during recovery.
		dir, err := store.files.Open(shardPath)
		if err != nil {
			return fmt.Errorf("open blob shard %s: %w", shard.Name(), err)
		}
		names, err := dir.Readdirnames(-1)
		dir.Close()
		if err != nil {
			return fmt.Errorf("read blob shard %s: %w", shard.Name(), err)
		}
		for _, name := range names {
			if !isLowerHexName(name, sha256.Size*2-2) {
				continue
			}
			digest := shard.Name() + name
			if _, ok := referenced[digest]; ok {
				continue
			}
			path := filepath.Join(shardPath, name)
			info, err := store.files.Lstat(path)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return fmt.Errorf("inspect blob %s/%s: %w", shard.Name(), name, err)
			}
			if !info.Mode().IsRegular() {
				continue
			}
			if err := store.files.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove orphan blob %s: %w", digest, err)
			}
		}
	}
	return nil
}

func isLowerHexName(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func validateKey(key Key) error {
	if key.Integration == "" || key.Project == "" || key.Compatibility == "" || key.Native == "" {
		return errors.New("integration, project, compatibility, and native key are required")
	}
	for name, value := range map[string]string{
		"integration": key.Integration, "project": key.Project, "compatibility": key.Compatibility,
		"native key": key.Native, "version": key.Version, "ref": key.Ref,
	} {
		limit := 512
		if name == "native key" {
			limit = 1024
		}
		if len(value) > limit || strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("%s is invalid or exceeds %d bytes", name, limit)
		}
	}
	return nil
}

func keyArgs(key Key) []any {
	return []any{key.Integration, key.Project, key.Compatibility, key.Native, key.Version, key.Ref}
}

func verifyFile(file *os.File, digest string, size int64) error {
	hash := sha256.New()
	written, err := io.Copy(hash, file)
	if err != nil {
		return fmt.Errorf("verify artifact: %w", err)
	}
	if written != size || hex.EncodeToString(hash.Sum(nil)) != digest {
		return ErrCorrupt
	}
	return nil
}

const selectEntryDigest = `SELECT digest FROM cache_entries
	WHERE integration = ? AND project = ? AND compatibility = ? AND native_key = ? AND version = ? AND ref_scope = ?`

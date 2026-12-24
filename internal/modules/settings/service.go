package settings

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/modules/library/api"
	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/httpserver"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/storage"
)

const (
	// checkTimeout bounds looking for the S3 credentials and checking the bucket
	// when the settings change. It is below the server's write timeout.
	checkTimeout = 8 * time.Second
	// credentialsTimeout bounds looking for the credentials to show them. Away
	// from AWS, looking for an IAM role waits until it.
	credentialsTimeout = 3 * time.Second
)

// Does not compile if the client could no longer get the answer.
const _ = uint64(httpserver.WriteTimeout - checkTimeout - time.Second)

// s3Storage is a storage that can check it reaches its bucket, as *storage.S3.
type s3Storage interface {
	storage.Storage
	Check(ctx context.Context) error
}

// Service reads and changes the storage settings, keeps the storage registry in
// step with them and moves files between the backends. It is safe for concurrent
// use.
type Service struct {
	conn     *sql.DB
	dialect  db.Dialect
	repo     *Repository
	registry *storage.Registry
	catalog  api.Catalog
	log      *slog.Logger
	mover    *Mover
	cleaner  *Cleaner

	// mu is held while the settings change, or a move or cleanup starts, so a move only
	// starts towards the active backend, the two never run together and the settings
	// never change under them.
	mu sync.Mutex

	problemMu sync.Mutex
	problem   string // why the S3 settings saved could not be applied

	// Replaced by tests.
	newS3                func(context.Context, storage.S3Options) (s3Storage, error)
	credentialsAvailable func(context.Context) bool
}

// NewService returns a Service that keeps the settings in conn and applies them
// to registry. catalog tells where the files of each book are. dialect must match
// the database behind conn; db.Open returns the two together. disk is that of the
// local backend, which a move must not fill.
func NewService(conn *sql.DB, dialect db.Dialect, registry *storage.Registry, catalog api.Catalog, disk *limit.Disk, log *slog.Logger) *Service {
	mover := NewMover(registry, catalog, log)
	mover.disk = disk
	return &Service{
		conn:                 conn,
		dialect:              dialect,
		repo:                 NewRepository(conn, dialect),
		registry:             registry,
		catalog:              catalog,
		log:                  log,
		mover:                mover,
		cleaner:              NewCleaner(registry, catalog, log),
		newS3:                newS3,
		credentialsAvailable: storage.CredentialsAvailable,
	}
}

func newS3(ctx context.Context, opts storage.S3Options) (s3Storage, error) {
	s, err := storage.NewS3(ctx, opts)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Load returns the saved storage settings.
func (s *Service) Load(ctx context.Context) (StorageSettings, error) {
	return s.repo.Load(ctx)
}

// Apply configures the registry with the saved settings. Call it once at startup.
// It only fails if the settings cannot be read. If S3 is configured but cannot be
// set up, or is active but cannot be reached, the error is logged, new files go to
// the local disk, and View reports the problem until the settings are saved again.
// The server keeps running, so the files on the local disk stay available.
func (s *Service) Apply(ctx context.Context) error {
	st, err := s.repo.Load(ctx)
	if err != nil {
		return err
	}
	if !st.S3.configured() {
		return nil
	}
	client, err := s.newS3(ctx, st.S3.options())
	if err != nil {
		s.setProblem(ctx, "S3 could not be set up, so the files stored there cannot be read", err)
		return nil
	}
	if err := s.registry.Set(storage.BackendS3, client); err != nil {
		return fmt.Errorf("apply storage settings: %w", err)
	}
	if st.ActiveBackend != storage.BackendS3 {
		return nil
	}
	if err := s.check(ctx, client); err != nil {
		s.setProblem(ctx, "S3 is the active backend but could not be used, so new files go to the local disk", err)
		return nil
	}
	if err := s.registry.SetActive(storage.BackendS3); err != nil {
		return fmt.Errorf("apply storage settings: %w", err)
	}
	return nil
}

func (s *Service) setProblem(ctx context.Context, msg string, err error) {
	s.log.ErrorContext(ctx, "storage settings not applied: "+msg, "err", err)
	s.problemMu.Lock()
	defer s.problemMu.Unlock()
	s.problem = msg + ": " + err.Error()
}

// StorageView is what a sudo user sees of the storage settings.
type StorageView struct {
	Settings StorageSettings
	// InUse is the backend new files go to. It is not the saved one when the
	// saved one could not be applied; Problem then says why.
	InUse                string
	CredentialsAvailable bool
	Problem              string
}

// View returns the saved settings and how they are applied.
func (s *Service) View(ctx context.Context) (StorageView, error) {
	st, err := s.repo.Load(ctx)
	if err != nil {
		return StorageView{}, err
	}
	inUse, _ := s.registry.Active()
	credCtx, cancel := context.WithTimeout(ctx, credentialsTimeout)
	defer cancel()
	v := StorageView{Settings: st, InUse: inUse, CredentialsAvailable: s.credentialsAvailable(credCtx)}
	s.problemMu.Lock()
	defer s.problemMu.Unlock()
	v.Problem = s.problem
	return v, nil
}

// Update validates in and saves it as the storage settings, then applies them.
// It returns an *InputError for invalid input, and refuses:
//   - any change while a move or a cleanup is running (ErrMoveRunning,
//     ErrCleanupRunning);
//   - removing the S3 settings while S3 is active (ErrS3Active);
//   - changing the bucket, endpoint or prefix, or removing them, while files are
//     stored on S3, which would lose them (ErrFilesOnS3);
//   - activating S3, or changing its settings, without credentials in the
//     environment (ErrNoCredentials) or with a bucket that cannot be reached and
//     written (*CheckError).
//
// The region and path style can change while files are on S3: they reach the
// same objects. Nothing changes if an error is returned. A change goes to the audit log,
// so ctx must be that of a request.
func (s *Service) Update(ctx context.Context, in StorageSettings) (StorageSettings, error) {
	in.normalize()
	if err := in.validate(); err != nil {
		return StorageSettings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mover.Running() {
		return StorageSettings{}, ErrMoveRunning
	}
	if s.cleaner.Running() {
		return StorageSettings{}, ErrCleanupRunning
	}
	old, err := s.repo.Load(ctx)
	if err != nil {
		return StorageSettings{}, err
	}
	if err := s.checkLocation(ctx, old, in); err != nil {
		return StorageSettings{}, err
	}
	var client s3Storage
	if s.needsClient(old, in) {
		if client, err = s.connect(ctx, in.S3); err != nil {
			return StorageSettings{}, err
		}
	}
	in.UpdatedAt = db.Now()
	inUse, _ := s.registry.Active()
	if err := s.save(ctx, in, changedStorage(old, in, inUse)); err != nil {
		return StorageSettings{}, err
	}
	if err := s.applyRegistry(in, client); err != nil {
		return StorageSettings{}, err
	}
	s.problemMu.Lock()
	s.problem = ""
	s.problemMu.Unlock()
	s.log.InfoContext(ctx, "storage settings changed", "active_backend", in.ActiveBackend, "s3_bucket", in.S3.Bucket)
	return in, nil
}

// save stores in and, if changed names any settings, records them in the audit log.
func (s *Service) save(ctx context.Context, in StorageSettings, changed []string) error {
	return db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
		if err := NewRepository(tx, s.dialect).Save(ctx, in); err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		return authapi.Audit(ctx, tx, s.dialect, actionSetStorage, strings.Join(changed, ", "))
	})
}

// checkLocation refuses to remove the S3 settings while S3 is active, and to
// move the S3 location while files are stored there.
func (s *Service) checkLocation(ctx context.Context, old, in StorageSettings) error {
	if !old.S3.configured() || old.S3.sameLocation(in.S3) {
		return nil
	}
	inUse, _ := s.registry.Active()
	if !in.S3.configured() && (old.ActiveBackend == storage.BackendS3 || inUse == storage.BackendS3) {
		return ErrS3Active
	}
	// The books not all on local have their file or cover on S3.
	n, err := s.catalog.CountFilesToMove(ctx, api.BackendLocal)
	if err != nil {
		return fmt.Errorf("count files on S3: %w", err)
	}
	if n > 0 {
		return ErrFilesOnS3
	}
	return nil
}

// needsClient reports whether in needs a new S3 client: the S3 settings change,
// S3 becomes active, or its client could not be set up at startup.
func (s *Service) needsClient(old, in StorageSettings) bool {
	if !in.S3.configured() {
		return false
	}
	if in.S3 != old.S3 {
		return true
	}
	if _, err := s.registry.Get(storage.BackendS3); err != nil {
		return true
	}
	inUse, _ := s.registry.Active()
	return in.ActiveBackend == storage.BackendS3 && inUse != storage.BackendS3
}

// connect returns a client for settings, once it has checked that it works.
func (s *Service) connect(ctx context.Context, settings S3Settings) (s3Storage, error) {
	client, err := s.newS3(ctx, settings.options())
	if err != nil {
		return nil, &CheckError{Err: err}
	}
	if err := s.check(ctx, client); err != nil {
		return nil, err
	}
	return client, nil
}

// check returns ErrNoCredentials or a *CheckError if client cannot be used.
func (s *Service) check(ctx context.Context, client s3Storage) error {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if !s.credentialsAvailable(ctx) {
		return ErrNoCredentials
	}
	if err := client.Check(ctx); err != nil {
		return &CheckError{Err: err}
	}
	return nil
}

// applyRegistry makes the registry match settings just saved. client is the new
// S3 client, or nil to keep the one there.
func (s *Service) applyRegistry(settings StorageSettings, client s3Storage) error {
	if client != nil {
		if err := s.registry.Set(storage.BackendS3, client); err != nil {
			return fmt.Errorf("apply storage settings: %w", err)
		}
	}
	if err := s.registry.SetActive(settings.ActiveBackend); err != nil {
		return fmt.Errorf("apply storage settings: %w", err)
	}
	if !settings.S3.configured() {
		if err := s.registry.Set(storage.BackendS3, nil); err != nil {
			return fmt.Errorf("apply storage settings: %w", err)
		}
	}
	return nil
}

// StartMove starts moving every book's file and covers to target, which must be
// the active backend so that new files do not land on the one being emptied. It
// returns an *InputError for an unknown backend, ErrTargetNotActive,
// ErrMoveRunning, ErrCleanupRunning or ErrMoverStopped. A move that starts goes to the
// audit log, so ctx must be that of a request.
func (s *Service) StartMove(ctx context.Context, target string) (MoveStatus, error) {
	if !api.ValidBackend(target) {
		return MoveStatus{}, &InputError{Field: "target", Reason: "must be local or s3"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if active, _ := s.registry.Active(); active != target {
		return MoveStatus{}, ErrTargetNotActive
	}
	if s.cleaner.Running() {
		return MoveStatus{}, ErrCleanupRunning
	}
	return s.mover.Start(ctx, target, func() error {
		return authapi.Audit(ctx, s.conn, s.dialect, actionStartMove, target)
	})
}

// MoveStatus returns the progress of the running move, or of the last one.
func (s *Service) MoveStatus() MoveStatus { return s.mover.Status() }

// CancelMove stops the running move and returns its status once it has stopped,
// or ErrNoMove. It goes to the audit log, like StartMove.
func (s *Service) CancelMove(ctx context.Context) (MoveStatus, error) {
	return s.mover.Cancel(func() error {
		return authapi.Audit(ctx, s.conn, s.dialect, actionCancelMove, "")
	})
}

// StartCleanup starts deleting the files that no book uses, or only counting them. It
// returns ErrMoveRunning, ErrCleanupRunning or ErrMoverStopped. One that deletes goes to
// the audit log, so ctx must be that of a request.
func (s *Service) StartCleanup(ctx context.Context, opts CleanupOptions) (CleanupStatus, error) {
	return s.startCleanup(ctx, opts, func() error {
		if opts.DryRun {
			return nil // changes nothing
		}
		detail := ""
		if opts.Force {
			detail = "force"
		}
		return authapi.Audit(ctx, s.conn, s.dialect, actionCleanup, detail)
	})
}

func (s *Service) startCleanup(ctx context.Context, opts CleanupOptions, record func() error) (CleanupStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mover.Running() {
		return CleanupStatus{}, ErrMoveRunning
	}
	return s.cleaner.Start(ctx, opts, record)
}

// CleanupStatus returns the progress of the running cleanup, or of the last one.
func (s *Service) CleanupStatus() CleanupStatus { return s.cleaner.Status() }

// Run waits for ctx to be cancelled, then stops the running move or cleanup, waits for it
// to stop and refuses new ones. Until then it starts the scheduled cleanups, as often as
// opts says. The first one comes a whole interval after the start of the server, never
// at once: that leaves time to turn them off after restoring a database. Run it in its
// own goroutine with the other jobs.
func (s *Service) Run(ctx context.Context, opts settingsapi.Options) {
	defer s.cleaner.Stop()
	defer s.mover.Stop()
	ticker := time.NewTicker(cleanupCheckEvery)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			every := opts.Current().CleanupInterval
			if every <= 0 {
				last = now // turning them on later starts a new interval
				continue
			}
			if now.Sub(last) < every {
				continue
			}
			// While a move runs, it is tried again at the next tick. Nobody asked for this
			// one, so only the server log has it. The audit log has who set the interval.
			if _, err := s.startCleanup(ctx, CleanupOptions{}, func() error { return nil }); err != nil {
				s.log.WarnContext(ctx, "scheduled cleanup not started", "err", err)
				continue
			}
			last = now
		}
	}
}

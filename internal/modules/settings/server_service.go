package settings

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/db"
)

// ServerOptions reads and changes the server options. It keeps the options in
// effect in memory, so Current never touches the database; there is one server
// process, so nothing else can change them behind its back. It is safe for
// concurrent use.
type ServerOptions struct {
	repo *ServerRepository
	env  EnvDefaults

	mu      sync.Mutex // held while the options change
	current atomic.Pointer[settingsapi.ServerOptions]
}

var _ settingsapi.Options = (*ServerOptions)(nil)

// NewServerOptions loads the saved server options from conn and returns a
// ServerOptions that keeps them. env gives the values that apply while none is
// saved, and the most upload_max_mb can be. dialect must match the database
// behind conn; db.Open returns the two together.
func NewServerOptions(ctx context.Context, conn *sql.DB, dialect db.Dialect, env EnvDefaults) (*ServerOptions, error) {
	s := &ServerOptions{repo: NewServerRepository(conn, dialect), env: env}
	saved, err := s.repo.Load(ctx)
	if err != nil {
		return nil, err
	}
	eff := saved.effective(env)
	s.current.Store(&eff)
	return s, nil
}

// Current returns the options in effect.
func (s *ServerOptions) Current() settingsapi.ServerOptions { return *s.current.Load() }

// UploadCeilingMB is the most upload_max_mb can be: UPLOAD_MAX_MB, else
// DefaultUploadMaxMB.
func (s *ServerOptions) UploadCeilingMB() int64 { return s.env.uploadCeilingMB() }

// Saved returns the options as saved, with nil for those taken from the
// environment.
func (s *ServerOptions) Saved(ctx context.Context) (SavedServerOptions, error) {
	return s.repo.Load(ctx)
}

// Update validates in and saves it as the server options, replacing every one
// of them, then puts it in effect. It returns an *InputError for invalid input.
// Nothing changes if an error is returned.
func (s *ServerOptions) Update(ctx context.Context, in SavedServerOptions) (SavedServerOptions, error) {
	in.normalize()
	if err := in.validate(s.env.uploadCeilingMB()); err != nil {
		return SavedServerOptions{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	in.UpdatedAt = time.Now().UTC()
	if err := s.repo.Save(ctx, in); err != nil {
		return SavedServerOptions{}, err
	}
	eff := in.effective(s.env)
	s.current.Store(&eff)
	return in, nil
}

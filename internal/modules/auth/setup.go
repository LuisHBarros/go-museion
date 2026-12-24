package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"log/slog"
)

// ErrSetupToken is returned by Register when no user exists yet and the setup token
// is missing or wrong.
var ErrSetupToken = errors.New("auth: a valid setup token is required")

// InitSetupToken sets the token that Register wants for the first account, so that
// whoever finds a new server first cannot become its sudo. If token is empty and there
// are no users, it makes one and logs it for the operator to read. That one is only in
// memory: a restart makes another, and several instances need a token of their own
// choice. Call it once, before the first request.
func (s *Service) InitSetupToken(ctx context.Context, token string, log *slog.Logger) error {
	if token == "" {
		hasUsers, err := s.HasUsers(ctx)
		if err != nil || hasUsers {
			return err
		}
		token = rand.Text()
		// A warning, or a server with LOG_LEVEL=warn could not be set up.
		log.WarnContext(ctx, "no users yet: the first one to register becomes sudo and needs this setup token", "setup_token", token)
	}
	s.setupHash = hashToken(token)
	return nil
}

// validSetupToken reports whether token is the setup token. None is, unless
// InitSetupToken has set one.
func (s *Service) validSetupToken(token string) bool {
	return s.setupHash != "" && subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(s.setupHash)) == 1
}

// mayRegister returns nil if a new account can be made now: the first one with the
// setup token, later ones while registration is open. It reports whether there are
// users already.
func (s *Service) mayRegister(ctx context.Context, repo *Repository, setupToken string) (hasUsers bool, err error) {
	hasUsers, err = repo.HasUsers(ctx)
	if err != nil {
		return false, err
	}
	if !hasUsers && !s.validSetupToken(setupToken) {
		return false, ErrSetupToken
	}
	if hasUsers && !s.opts.Current().RegistrationOpen {
		return true, ErrRegistrationClosed
	}
	return hasUsers, nil
}

package auth

import (
	"context"
	"errors"
	"time"

	"go-museion/internal/platform/db"
)

// Errors of the user management methods, besides ErrUserNotFound:
//   - ErrLastSudo: the change would leave no sudo who can log in.
//   - ErrOwnAccount: a sudo tried to disable or delete themselves.
var (
	ErrLastSudo   = errors.New("auth: the last active sudo")
	ErrOwnAccount = errors.New("auth: cannot disable or delete your own account")
)

// ListUsers returns one page of users by username, and how many there are in all.
// Only those with search in their username or email count, unless it is empty.
func (s *Service) ListUsers(ctx context.Context, search string, limit, offset int) (users []*User, total int64, err error) {
	repo := NewRepository(s.conn, s.dialect)
	search = normalize(search)
	if total, err = repo.CountUsers(ctx, search); err != nil {
		return nil, 0, err
	}
	if users, err = repo.ListUsers(ctx, search, limit, offset); err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// CreateUser stores a new user with this role, also while registration is closed.
// It returns the same errors as Register, or ErrInvalidRole.
func (s *Service) CreateUser(ctx context.Context, username, email, password string, role Role) (*User, error) {
	if !role.Valid() {
		return nil, ErrInvalidRole // before the hashing
	}
	username, email, hash, err := checkAccount(username, email, password)
	if err != nil {
		return nil, err
	}
	user, err := NewUser(username, email, hash, role)
	if err != nil {
		return nil, err
	}
	if err := NewRepository(s.conn, s.dialect).CreateUser(ctx, user); err != nil {
		return nil, err
	}
	return user, nil
}

// SetRole changes the role of a user, from their next request on. It returns
// ErrLastSudo rather than demote the last active sudo.
func (s *Service) SetRole(ctx context.Context, id int64, role Role) (*User, error) {
	if !role.Valid() {
		return nil, ErrInvalidRole
	}
	return s.changeUser(ctx, id, role != RoleSudo, func(repo *Repository, u *User) error {
		u.Role = role
		return repo.SetRole(ctx, id, role)
	})
}

// SetDisabled disables a user, which also ends their sessions, or enables them
// again. actorID is the sudo who asks: disabling themselves gives ErrOwnAccount.
func (s *Service) SetDisabled(ctx context.Context, actorID, id int64, disabled bool) (*User, error) {
	if disabled && actorID == id {
		return nil, ErrOwnAccount
	}
	return s.changeUser(ctx, id, disabled, func(repo *Repository, u *User) error {
		if disabled == u.Disabled() {
			return nil // keeps the time they were first disabled
		}
		u.DisabledAt = nil
		if disabled {
			now := time.Now().UTC()
			u.DisabledAt = &now
			if err := repo.DeleteUserSessions(ctx, id); err != nil {
				return err
			}
		}
		return repo.SetDisabledAt(ctx, id, u.DisabledAt)
	})
}

// ResetPassword gives the user a new password and ends all their sessions. The
// password has to pass the same checks as in Register.
func (s *Service) ResetPassword(ctx context.Context, id int64, password string) error {
	if err := verifyPasswordStrength(password); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	_, err = s.changeUser(ctx, id, false, func(repo *Repository, _ *User) error {
		if err := repo.UpdatePasswordHash(ctx, id, hash); err != nil {
			return err
		}
		return repo.DeleteUserSessions(ctx, id)
	})
	return err
}

// DeleteUser removes the user and everything that is theirs: sessions,
// collections and reading progress. actorID is the sudo who asks: deleting
// themselves gives ErrOwnAccount.
func (s *Service) DeleteUser(ctx context.Context, actorID, id int64) error {
	if actorID == id {
		return ErrOwnAccount
	}
	_, err := s.changeUser(ctx, id, true, func(repo *Repository, _ *User) error {
		return repo.DeleteUser(ctx, id)
	})
	return err
}

// changeUser runs change on the user with this id and returns them as change left
// them, or ErrUserNotFound. removesSudo says that the user will not be an active
// sudo afterwards; if they are the last one, it returns ErrLastSudo instead.
//
// The transaction is serializable, so two sudos who demote each other at the same
// time cannot both pass the check: the database aborts one of the two, and its
// retry then sees the other's change.
func (s *Service) changeUser(ctx context.Context, id int64, removesSudo bool, change func(*Repository, *User) error) (*User, error) {
	var user *User
	err := s.serializable(ctx, func(tx db.Querier) (err error) {
		repo := NewRepository(tx, s.dialect)
		if user, err = repo.GetUserByID(ctx, id); err != nil {
			return err
		}
		if removesSudo && user.Role == RoleSudo && !user.Disabled() {
			ok, err := repo.HasOtherActiveSudo(ctx, id)
			if err != nil {
				return err
			}
			if !ok {
				return ErrLastSudo
			}
		}
		return change(repo, user)
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

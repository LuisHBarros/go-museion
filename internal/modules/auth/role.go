package auth

import (
	"errors"
	"fmt"

	"go-museion/internal/modules/auth/api"
)

// Role is a user's level of access. Roles are ordered: see AtLeast. The zero
// value is not a valid role and grants nothing.
type Role string

// The known roles, lowest first. RoleUser is an ordinary account; RoleSudo is
// the administrator, given to the first user who registers. The database schema
// only accepts these values.
const (
	RoleUser Role = api.RoleUser
	RoleSudo Role = api.RoleSudo
)

var roles = map[Role]int{
	RoleUser: 0,
	RoleSudo: 1,
}

// ErrInvalidRole is returned by ParseRole and NewUser for a role that is not one
// of the known ones.
var ErrInvalidRole = errors.New("invalid role")

// Valid reports whether r is one of the known roles. The match is exact, so
// "Sudo" is not valid.
func (r Role) Valid() bool {
	_, ok := roles[r]
	return ok
}

// AtLeast reports whether r has the required level of access or higher.
func (r Role) AtLeast(required Role) bool {
	return r.Valid() && required.Valid() && roles[r] >= roles[required]
}

// ParseRole converts untrusted input into a Role.
func ParseRole(s string) (Role, error) {
	r := Role(s)
	if !r.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidRole, s)
	}
	return r, nil
}

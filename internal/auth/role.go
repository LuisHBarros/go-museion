package auth

import (
	"errors"
	"fmt"
)

type Role string

const (
	RoleUser Role = "user"
	RoleSudo Role = "sudo"
)

var roles = map[Role]int{
	RoleUser: 0,
	RoleSudo: 1,
}

var ErrInvalidRole = errors.New("invalid role")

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

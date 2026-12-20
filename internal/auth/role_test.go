package auth

import (
	"errors"
	"testing"
)

func TestRoleAtLeast(t *testing.T) {
	const unknown Role = "unknown"
	tests := []struct {
		name     string
		role     Role
		required Role
		want     bool
	}{
		{"user meets user", RoleUser, RoleUser, true},
		{"user below sudo", RoleUser, RoleSudo, false},
		{"sudo above user", RoleSudo, RoleUser, true},
		{"sudo meets sudo", RoleSudo, RoleSudo, true},
		// Unknown roles look up as level 0, the same as RoleUser, so these
		// fail if the Valid checks are removed.
		{"unknown role", unknown, RoleUser, false},
		{"empty role", "", RoleUser, false},
		{"unknown required", RoleSudo, unknown, false},
		{"empty required", RoleSudo, "", false},
		{"same unknown role", unknown, unknown, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.role.AtLeast(tt.required); got != tt.want {
				t.Errorf("Role(%q).AtLeast(%q) = %v, want %v", tt.role, tt.required, got, tt.want)
			}
		})
	}
}

func TestParseRole(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Role
		wantErr error
	}{
		{"user", "user", RoleUser, nil},
		{"sudo", "sudo", RoleSudo, nil},
		{"unknown", "unknown", "", ErrInvalidRole},
		{"empty", "", "", ErrInvalidRole},
		{"case differs", "Sudo", "", ErrInvalidRole},
		{"trailing space", "sudo ", "", ErrInvalidRole},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRole(tt.input)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ParseRole(%q) error = %v, want %v", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseRole(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

package domain

import (
	"errors"
	"regexp"
)

// Role of a member.
type Role string

// Roles.
const (
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
)

// Status of a member.
type Status string

// Statuses. A removed member may do nothing.
const (
	StatusActive  Status = "active"
	StatusRemoved Status = "removed"
)

// Member is a person who signed in.
type Member struct {
	ID     int64
	Email  string
	Name   string
	Role   Role
	Status Status
}

// Active reports whether the member may act at all.
func (m Member) Active() bool { return m.Status == StatusActive }

// IsAdmin reports whether the member is an active administrator.
func (m Member) IsAdmin() bool { return m.Role == RoleAdmin && m.Active() }

// LibraryKind tells a shared library from a member's private working copy.
type LibraryKind string

// Library kinds.
const (
	KindLibrary   LibraryKind = "library"
	KindWorkspace LibraryKind = "workspace"
)

// Visibility of a library: private to its owner and grantees, or readable by every member.
type Visibility string

// Visibilities.
const (
	VisibilityPrivate Visibility = "private"
	VisibilityGlobal  Visibility = "global"
)

// Library is an indexed code base with releases.
type Library struct {
	ID         int64
	OwnerID    int64
	Name       string
	Language   string
	Kind       LibraryKind
	Visibility Visibility
}

// Project is a member's selection of libraries an agent connection works with.
type Project struct {
	ID      int64
	OwnerID int64
	Slug    string
	Name    string
}

// The working copy appears in a project under this alias, with this version.
const (
	WorkspaceAlias   = "workspace"
	WorkspaceVersion = "live"
)

var (
	namePattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,62}$`)
)

// CheckName validates a library name, alias or project name; what names the field in the message.
func CheckName(value, what string) error {
	if !namePattern.MatchString(value) {
		return errors.New(what + " must be 1-63 characters: letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	return nil
}

// CheckVersion validates a release version.
func CheckVersion(value string) error {
	if !versionPattern.MatchString(value) {
		return errors.New("version must be 1-63 characters: letters, digits, '.', '_', '+' or '-'")
	}
	return nil
}

// CheckAlias validates the alias of a library in a project; the working copy's alias is reserved.
func CheckAlias(value string) error {
	if err := CheckName(value, "alias"); err != nil {
		return err
	}
	if value == WorkspaceAlias {
		return errors.New("'" + WorkspaceAlias + "' is reserved for your working copy")
	}
	return nil
}

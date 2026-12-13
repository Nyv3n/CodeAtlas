package domain

// GrantLevel is what a grant on a library allows.
type GrantLevel string

// Grant levels.
const (
	GrantRead     GrantLevel = "read"
	GrantMaintain GrantLevel = "maintain"
)

// Who may do what with a library:
//
//	read      own it, or it is global, or a grant exists (read or maintain); a working copy only by its owner
//	maintain  own it, or a maintain grant (index, re-index, delete releases, descriptions)
//	manage    own it, or be an administrator; working copies only by their owner (grants, deletion, source link)
//
// Administrators get no implicit read access to private content (D-021). A removed member may do nothing.
// grant is the member's grant on the library, or nil.

// CanRead reports whether m may read lib.
func CanRead(m Member, lib Library, grant *GrantLevel) bool {
	if !m.Active() {
		return false
	}
	if lib.Kind == KindWorkspace {
		return lib.OwnerID == m.ID
	}
	return lib.OwnerID == m.ID || lib.Visibility == VisibilityGlobal || grant != nil
}

// CanMaintain reports whether m may index into lib and change its releases and descriptions.
func CanMaintain(m Member, lib Library, grant *GrantLevel) bool {
	if !m.Active() {
		return false
	}
	if lib.OwnerID == m.ID {
		return true
	}
	return lib.Kind == KindLibrary && grant != nil && *grant == GrantMaintain
}

// CanManage reports whether m may change lib's grants, source link, visibility or delete it.
func CanManage(m Member, lib Library) bool {
	if !m.Active() {
		return false
	}
	return lib.OwnerID == m.ID || (m.IsAdmin() && lib.Kind == KindLibrary)
}

// CanSeeProject reports whether m sees project p; shared tells whether p's owner shared it with m.
// Administrators see no project they are not part of.
func CanSeeProject(m Member, p Project, shared bool) bool {
	return m.Active() && (p.OwnerID == m.ID || shared)
}

// OwnsProject reports whether m owns project p (only the owner changes its libraries and sharing).
func OwnsProject(m Member, p Project) bool {
	return m.Active() && p.OwnerID == m.ID
}

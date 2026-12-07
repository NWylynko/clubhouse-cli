package controlplane

// MemberLabel is how a person is shown to teammates. The member name stays the
// identity (the client/<name> branch, rejoin), so a signed-in member is shown
// as "Ada Lovelace ✓ (nick)" and everyone else as their member name.
func MemberLabel(name string, verified bool, accountName string) string {
	switch {
	case !verified:
		return name
	case accountName == "" || accountName == name:
		return name + " ✓"
	default:
		return accountName + " ✓ (" + name + ")"
	}
}

func (m Member) Label() string { return MemberLabel(m.Name, m.Verified, m.AccountName) }

func SignInNote(verified bool) string {
	if verified {
		return "signed in"
	}
	return "not signed in"
}

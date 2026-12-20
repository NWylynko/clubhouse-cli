package conductor

func ResetSandboxNotes() { sandboxNotes.reset() }

func SetSandboxGOOS(goos string) (restore func()) {
	prev := sandboxGOOS
	sandboxGOOS = goos
	return func() { sandboxGOOS = prev }
}

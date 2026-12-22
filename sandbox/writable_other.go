//go:build !unix

package sandbox

func writable(string) bool { return false }

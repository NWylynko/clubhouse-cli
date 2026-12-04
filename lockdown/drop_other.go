//go:build !linux

package lockdown

import "errors"

func dropAndExec(uid, gid int, env []string) error {
	return errors.New("dropping privileges is only implemented on linux")
}

func setUnprivilegedPortStart() error { return nil }

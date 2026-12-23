//go:build !unix

package devserver

import "time"

type proc struct{}

func descendants(int) []proc { return nil }

func stopProcs([]proc) {}

func endProcs([]proc, time.Time) {}

package devserver

import (
	"context"

	"github.com/nwylynko/clubhouse-cli/sandbox"
	"github.com/nwylynko/clubhouse-cli/session"
)

var devCommand = sandbox.DevCommand

func InSandbox(ctx context.Context, dir string, args, env []string) ([]string, []string, string) {
	args, env, note := devCommand(ctx, session.Home(), dir, args, env)
	if note != "" {
		devLog.Warnf("%s", note)
	}
	return args, env, note
}

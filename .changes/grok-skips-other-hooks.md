type: improved

When club runs Grok to merge, fix or set up a project, Grok no longer runs the hooks you set up for Claude Code or Cursor. Hooks in `~/.grok/hooks` still run, because Grok has no way to skip them for one run.

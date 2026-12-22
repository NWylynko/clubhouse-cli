type: new

club now installs Anthropic's sandbox (srt) by itself on macOS and Linux and runs your project's dev server, installs, migrations and seeds inside it, so your teammates' code can't read your SSH keys, credentials or other private files; it still reaches the internet. To turn it off, start club with `--sandbox off` (or set `CLUB_SANDBOX=off`).

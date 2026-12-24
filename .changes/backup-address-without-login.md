type: improved

`--mirror` and the form's "github backup" now refuse an `https://` address with a user name or password in it, and tell you to set `GITHUB_TOKEN` instead. `ssh://git@github.com/org/repo.git` now works as a backup address too.

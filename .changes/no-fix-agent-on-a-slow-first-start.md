type: fixed

The error-watcher no longer starts a fix agent while a project installs and boots for the first time, or when the dev server only prints its normal startup lines. When it does step in because the dev server stopped answering, it now says why instead of "ERROR: unknown".

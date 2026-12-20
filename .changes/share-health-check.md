type: fixed

In a `club share` session, the error watcher now notices a dev server that stops answering or returns server errors without logging anything, and starts a fix. It used to miss these whenever the conductor started before the dev server's address was published.

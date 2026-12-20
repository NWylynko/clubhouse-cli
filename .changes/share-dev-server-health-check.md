type: fixed

In a session started with `club share`, the error-watcher now notices a dev server that stops answering or answers with a server error, and starts a fix after a few seconds. Before, it only reacted to errors in the dev server's output. It never acts on this in the session's first three minutes, while the dev server may still be installing or starting.

type: improved

The session's merge and fix agents now run with no tools, and the setup agent runs inside its own sandbox (Claude Code's, Codex's or Grok's), the same way on Linux and macOS, with your credential folders hidden from it. If your Claude Code or Codex is too old for that, club says so once and asks you to update. If the agent's sandbox can't start on your machine, club says so once and runs setup without it, so setup with Codex now works there too. Codex no longer runs your own Codex hooks during club's merge, fix and setup runs.

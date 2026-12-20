type: improved

On Linux, when Anthropic's sandbox (`srt`) is installed and works on your machine, the session's merge agent now runs Claude Code inside it, so code from teammates can't make it read your SSH keys or cloud credentials, write outside its own checkout, or reach your local network. Without `srt` nothing changes; on macOS, and for Grok, the merge agent still runs without a sandbox for now.

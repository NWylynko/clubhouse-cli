type: improved

On macOS, the merge agent now runs inside Anthropic's sandbox (srt), as it already did on Linux, so it can't read your SSH keys, write outside the session, or reach your home network. `club doctor` says whether it is sandboxed on your Mac and how to install srt if it isn't.

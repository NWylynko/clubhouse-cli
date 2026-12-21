type: improved

On macOS, the merge agent now runs inside Anthropic's sandbox (srt), as it already did on Linux: it can't read files such as ~/.ssh, ~/.aws or ~/.config/gh, write outside the session, or reach your home network, though Keychain items that other tools saved with the `security` command can still be read from inside it. `club doctor` says whether it's sandboxed on your Mac, and how to install srt if it isn't.

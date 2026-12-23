type: fixed

Stopping club while it installs your project's dependencies, or runs its migrations, now stops everything they started, instead of leaving downloads or package scripts running in the background. An install that asks for input, like a password for a private package, now fails right away with that tool's own message instead of waiting with nothing on screen.

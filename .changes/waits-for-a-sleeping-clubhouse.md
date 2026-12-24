type: fixed

`club` now waits up to 30 seconds when Clubhouse has been idle and is still waking up, and tells you that is what it is waiting for. Before, commands like `club`, `club end`, `club resume` and rejoining a session could fail after about 10 seconds, sometimes blaming your internet connection.

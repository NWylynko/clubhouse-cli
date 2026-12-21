type: fixed

When the session's git moved and the old host was slow to let go, git could be left with nobody serving it, so nobody could sync until someone restarted. Now another member picks it up on its own as soon as the old host has let go.

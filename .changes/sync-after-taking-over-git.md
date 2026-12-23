type: fixed

On a control plane without a relay, `club sync` works on the machine that takes over a session's git when the machine serving it leaves. Before, it kept trying to reach the machine that had left.

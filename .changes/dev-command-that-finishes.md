type: improved

When a project's dev command finishes on its own (a build or an export rather than a server), club now says so after the second clean exit and stops restarting it. Before, it restarted it until it gave up, as if the server kept crashing.

type: improved

When the merger resolves a conflict, it now works in a separate copy of the project, so the app you see while it works never shows half-merged files. Fixing a dev-server error no longer holds up merges, and a resolution that still has conflict markers in it is refused instead of reaching main.

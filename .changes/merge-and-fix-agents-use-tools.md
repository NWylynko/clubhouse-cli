type: improved

The merge and error-fix agents now work in a real copy of the project with their usual tools, inside their own sandbox, like the setup agent. They can look around the project, change more than one file when a fix needs it, and run the project's checks before they finish. Where the sandbox can't start on your machine, they keep working text-only as before; `club doctor` says which. If the merge agent runs out of time, club tries that merge once more text-only before asking you to resolve it.

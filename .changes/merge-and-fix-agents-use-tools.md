type: improved

The merge and error-fix agents can now look around your project, change several files for one fix, and run the project's checks before they finish. They work in a temporary copy of the project, inside your agent CLI's own sandbox, as the setup agent does. Before, club only sent them text and used the text they sent back. They still work that way if the sandbox can't start on your machine; `club doctor` says which applies.

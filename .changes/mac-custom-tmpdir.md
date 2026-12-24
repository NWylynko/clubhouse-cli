type: fixed

On a Mac with `TMPDIR` set to a folder of your own, project commands that club runs in the sandbox can use macOS's own temp folder again. Before, tools that ignore `TMPDIR`, such as `mktemp`, failed with "Operation not permitted".

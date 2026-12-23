type: fixed

`club box run` now exits as soon as the command on the box finishes, with that command's exit code. Before, it could stay open until its own input closed, so a script or coding agent running it hung, and every failure came back as exit code 1. A box started by an older version of `club` can still keep it open.

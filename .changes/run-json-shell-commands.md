type: fixed

The `install` and `dev` commands in `.club/run.json` (and `--install`/`--dev`) now run as shell commands, so `&&`, `||`, pipes, parentheses, redirects and quotes work. Before, a line like `python3 -m venv .venv && .venv/bin/pip install -r requirements.txt` was split on spaces and failed.

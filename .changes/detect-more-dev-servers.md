type: fixed

Projects in Python (FastAPI, Django, Flask), PHP (Laravel, Symfony), Ruby (Rails, Sinatra), Rust, Bun and Expo now get a session dev server without writing `.club/run.json` by hand, so `club site` serves them. A dev command in `run.json` can also use `$PORT`, which `club` fills in with the session's port.

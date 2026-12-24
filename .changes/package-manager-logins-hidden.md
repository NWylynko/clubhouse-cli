type: improved

club's sandboxes now hide more of your saved logins. A project's installs, dev server, migrations and seeds, and the agents club runs, can't read your RubyGems, Bundler, Composer, cargo, Poetry or uv logins, and those agents can't read your Cloudflare (`wrangler`) login either. If a Bundler, Composer, cargo, Poetry or uv install fails and you have such a login, club names the environment variable to set instead.

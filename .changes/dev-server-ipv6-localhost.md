type: fixed

`club dev` and the session's site now work when the dev server listens only on IPv6 localhost (`[::1]`), as Vite does by default on a Mac. Before, `club dev` never printed its URL and teammates couldn't open the site. If no port turns up within 30 seconds, `club dev` now says so and keeps waiting.

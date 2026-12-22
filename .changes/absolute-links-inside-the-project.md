type: fixed

club now reads and writes project files that are links written as a full path (like `/Users/me/app/docs/notes.md`) to another file in the same project, instead of refusing them. Relative links already worked, and links that leave the project are still refused.

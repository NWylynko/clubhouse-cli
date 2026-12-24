type: fixed

Ctrl-C now ends `club box run` straight away and stops the command on the box, along with everything it started, such as a dev server behind `npm run dev`. The command also stops if your laptop closes or loses its connection for about a minute. The box needs this version of `club` too: on an older box, some of it can keep running.

class: additive

An old client keeps working: the session snapshot gains an optional demo field and the control plane gains PUT /v1/sessions/{pin}/demo, demo.on and demo.off events and a demo-mode merge refusal reason, all of which an old client never sends and ignores when it reads them — though while demo mode is on, a new merger holds an old client's sync until demo mode is off.

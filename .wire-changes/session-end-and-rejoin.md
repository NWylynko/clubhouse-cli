class: additive

An old client keeps working: the control plane now appends a session.ended event when a member ends the session, which an old client logs as an unknown event kind and ignores, and its member secret simply stops working as it always did when a session expired.

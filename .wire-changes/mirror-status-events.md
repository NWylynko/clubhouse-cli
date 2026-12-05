class: additive

An old client keeps working: a host with a durability mirror now publishes `mirror.failed` (one fixed reason code: `auth_failed`, `no_token`, `network`, `rejected` or `unknown`, plus an optional attempt count and since-timestamp) and `mirror.recovered` session events, which an old client's feed shows by their raw kind and otherwise ignores.

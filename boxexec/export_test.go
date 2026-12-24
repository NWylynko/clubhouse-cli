package boxexec

import "time"

func SetAlive(every, gone time.Duration) { aliveEvery, aliveGone = every, gone }

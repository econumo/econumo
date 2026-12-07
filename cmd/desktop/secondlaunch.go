package main

import (
	"errors"
	"time"
)

const (
	secondLaunchWait  = 10 * time.Second
	secondLaunchEvery = 100 * time.Millisecond
)

// waitForRunningCopy handles a launch that found the instance lock held. Only
// a visible window counts as the running copy: a copy that is quitting hides
// its window first and then drains its server, so while no window shows the
// lock is retried, and once it frees up the launch gets its release and starts
// normally. A visible window is brought forward and ends the launch (nil
// release, nil error), as does the deadline: a copy still starting (backup,
// migrations) has neither a window nor a free lock.
func waitForRunningCopy(findVisible func() bool, focus func(), tryLock func() (func(), error), now func() time.Time, sleep func(time.Duration), wait, every time.Duration) (func(), error) {
	deadline := now().Add(wait)
	for {
		if findVisible() {
			focus()
			return nil, nil
		}
		release, err := tryLock()
		if err == nil {
			return release, nil
		}
		if !errors.Is(err, errAlreadyRunning) {
			return nil, err
		}
		if !now().Before(deadline) {
			return nil, nil
		}
		sleep(every)
	}
}

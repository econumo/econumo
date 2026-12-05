package notification

import "time"

// SetTimingsForTest shortens every interval so tests run in milliseconds.
func (w *Worker) SetTimingsForTest(d time.Duration, conflict time.Duration) {
	w.reconcileEvery, w.purgeEvery, w.dispatchEvery = d, d, d
	w.renewEvery, w.acquireEvery = d, d
	w.botUnknownWait, w.minPollGap = d, d
	w.conflictBackoff = conflict
	w.backoff = []time.Duration{d}
}

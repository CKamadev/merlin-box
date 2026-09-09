package handlers

// heavyTaskGate serializes operations that can transiently retain a complete
// subscription/rule payload and rebuild a runtime configuration.  Per-request
// semaphores alone still allow a rule update and a subscription refresh to
// overlap; this process-wide gate keeps the peak predictable on MTK devices.
var heavyTaskGate = make(chan struct{}, 1)

func tryAcquireHeavyTask() bool {
	select {
	case heavyTaskGate <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseHeavyTask() {
	select {
	case <-heavyTaskGate:
	default:
	}
}

package effect

import "testing"

func TestStatusTransitions(t *testing.T) {
	allowed := [][2]Status{
		{StatusPending, StatusDispatchStarted}, {StatusPending, StatusCancelledBeforeDispatch},
		{StatusDispatchStarted, StatusSucceeded}, {StatusDispatchStarted, StatusUnknown},
		{StatusDispatchStarted, StatusDefinitelyFailed}, {StatusUnknown, StatusSucceeded},
	}
	for _, a := range allowed {
		if !CanTransition(a[0], a[1]) {
			t.Errorf("%s -> %s rejected", a[0], a[1])
		}
	}
	// Completed receipts are immutable, and pending cannot skip the dispatch marker.
	for _, a := range [][2]Status{{StatusSucceeded, StatusUnknown}, {StatusPending, StatusSucceeded}, {StatusDefinitelyFailed, StatusSucceeded}} {
		if CanTransition(a[0], a[1]) {
			t.Errorf("%s -> %s allowed", a[0], a[1])
		}
	}
	if StatusUnknown.Terminal() || !StatusSucceeded.Terminal() {
		t.Fatal("terminal classification wrong")
	}
}

package tray

import "testing"

func TestAcquireSingleInstance(t *testing.T) {
	release, ok := Acquire()
	if !ok {
		t.Fatal("first Acquire() returned ok=false, want true")
	}
	if release == nil {
		t.Fatal("first Acquire() returned nil release func")
	}
	defer release()

	release2, ok2 := Acquire()
	if ok2 {
		if release2 != nil {
			release2()
		}
		t.Fatal("second Acquire() while held returned ok=true, want false")
	}
	if release2 != nil {
		t.Fatal("second Acquire() while held returned non-nil release func, want nil")
	}
}

func TestAcquireReacquireAfterRelease(t *testing.T) {
	release, ok := Acquire()
	if !ok {
		t.Fatal("initial Acquire() returned ok=false, want true")
	}
	release()
	// Double release must be safe.
	release()

	release2, ok2 := Acquire()
	if !ok2 {
		t.Fatal("Acquire() after release returned ok=false, want true")
	}
	defer release2()
}

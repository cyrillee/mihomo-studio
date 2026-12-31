package ratelimit

import (
	"strconv"
	"testing"
	"time"
)

func TestLimiterOverflowFailsClosedWithoutResettingExistingBuckets(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	l := New(2, time.Minute)
	l.now = func() time.Time { return now }

	// Exhaust attacker bucket.
	if ok, _ := l.Allow("attacker"); !ok {
		t.Fatal("first attempt should be allowed")
	}
	if ok, _ := l.Allow("attacker"); !ok {
		t.Fatal("second attempt should be allowed")
	}
	if ok, _ := l.Allow("attacker"); ok {
		t.Fatal("third attempt should be rate limited")
	}

	// Fill table up to maxKeys with distinct unseen keys.
	for i := 0; i < maxKeys-1; i++ {
		if ok, _ := l.Allow("flood-" + strconv.Itoa(i)); !ok {
			t.Fatalf("unexpected rejection at key %d", i)
		}
	}
	sweepsAtFull := l.sweepCount

	// Within sweepCooldown, a burst of unseen keys must fail closed in O(1) without rescanning.
	now = now.Add(time.Second)
	for i := 0; i < 500; i++ {
		if ok, _ := l.Allow("overflow-cooldown-" + strconv.Itoa(i)); ok {
			t.Fatalf("expected unseen key %d beyond maxKeys to fail closed", i)
		}
	}
	if l.sweepCount != sweepsAtFull {
		t.Fatalf("expected 0 sweeps during cooldown window, got %d extra sweeps", l.sweepCount-sweepsAtFull)
	}

	// After sweepCooldown elapses (still within idle window), a burst of unseen keys may
	// trigger at most ONE throttled sweep and still fail closed.
	now = now.Add(defaultSweepCooldown)
	for i := 0; i < 500; i++ {
		if ok, _ := l.Allow("overflow-post-cooldown-" + strconv.Itoa(i)); ok {
			t.Fatalf("expected unseen key %d beyond maxKeys to fail closed after cooldown", i)
		}
	}
	if l.sweepCount != sweepsAtFull+1 {
		t.Fatalf("expected exactly 1 throttled sweep after cooldown, got %d", l.sweepCount-sweepsAtFull)
	}

	// Attacker bucket must STILL be rate-limited (table was not wiped).
	if ok, _ := l.Allow("attacker"); ok {
		t.Fatal("attacker bucket was unexpectedly reset after table saturation")
	}

	// After idle window passes, stale buckets are swept cleanly.
	now = now.Add(2 * time.Minute)
	if ok, _ := l.Allow("fresh-after-idle"); !ok {
		t.Fatal("expected unseen key to succeed after idle sweep")
	}
}

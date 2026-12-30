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

	// Unseen key beyond capacity must fail closed rather than clearing the table.
	if ok, _ := l.Allow("overflow-new-key"); ok {
		t.Fatal("expected unseen key beyond maxKeys to fail closed")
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

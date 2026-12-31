package utils

import (
	"testing"
	"time"
)

func TestUnionAndSplitTimerIDUnix(t *testing.T) {
	str := UnionTimerIDUnix(42, 1725945600000)
	timerID, unix, err := SplitTimerIDUnix(str)
	if err != nil {
		t.Fatalf("SplitTimerIDUnix(%q) returned err: %v", str, err)
	}
	if timerID != 42 || unix != 1725945600000 {
		t.Fatalf("SplitTimerIDUnix(%q) = (%d, %d), want (42, 1725945600000)", str, timerID, unix)
	}
}

func TestSplitTimerIDUnixInvalidInput(t *testing.T) {
	for _, str := range []string{"", "1", "1_2_3", "a_b", "1_x", "_100", "1_", "-1_100"} {
		timerID, unix, err := SplitTimerIDUnix(str)
		if err == nil {
			t.Errorf("SplitTimerIDUnix(%q) = (%d, %d, nil), want error", str, timerID, unix)
		}
	}
}

func TestSplitTimeBucket(t *testing.T) {
	key := "2026-09-10 10:05_3"
	got, bucket, err := SplitTimeBucket(key)
	if err != nil {
		t.Fatalf("SplitTimeBucket(%q) returned err: %v", key, err)
	}
	want := time.Date(2026, 9, 10, 10, 5, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("SplitTimeBucket(%q) time = %v, want %v", key, got, want)
	}
	if bucket != 3 {
		t.Fatalf("SplitTimeBucket(%q) bucket = %d, want 3", key, bucket)
	}
}

func TestSplitTimeBucketInvalidInput(t *testing.T) {
	if _, _, err := SplitTimeBucket("no-underscore-here"); err == nil {
		t.Error("SplitTimeBucket with missing underscore returned nil error, want error")
	}
	if _, _, err := SplitTimeBucket("2026-09-10 10:05_x"); err == nil {
		t.Error("SplitTimeBucket with non-numeric bucket returned nil error, want error")
	}
}

func Test_TruncateToStep(t *testing.T) {
	base := time.Date(2026, 11, 12, 10, 20, 33, 0, time.Local)

	if got := TruncateToStep(base, time.Hour); !got.Equal(time.Date(2026, 11, 12, 10, 0, 0, 0, time.Local)) {
		t.Fatalf("TruncateToStep(10:20, 1h) = %v, want 10:00", got)
	}
	if got := TruncateToStep(base, 30*time.Minute); !got.Equal(time.Date(2026, 11, 12, 10, 0, 0, 0, time.Local)) {
		t.Fatalf("TruncateToStep(10:20, 30m) = %v, want 10:00", got)
	}
	if got := TruncateToStep(base.Add(10*time.Minute), 30*time.Minute); !got.Equal(time.Date(2026, 11, 12, 10, 30, 0, 0, time.Local)) {
		t.Fatalf("TruncateToStep(10:30, 30m) = %v, want 10:30", got)
	}

	// Windows must be contiguous: trunc(t+step) == trunc(t)+step.
	for _, step := range []time.Duration{time.Hour, 30 * time.Minute, 20 * time.Minute} {
		cur := base
		for i := 0; i < 8; i++ {
			w1 := TruncateToStep(cur.Add(step), step)
			w0 := TruncateToStep(cur, step)
			if !w1.Equal(w0.Add(step)) && !w1.Equal(w0) {
				t.Fatalf("windows not contiguous for step %v at %v: %v -> %v", step, cur, w0, w1)
			}
			cur = cur.Add(step)
		}
	}
}

func Test_GetForwardTwoMigrateStepEnd(t *testing.T) {
	base := time.Date(2026, 11, 12, 10, 20, 0, 0, time.Local)

	if got := GetForwardTwoMigrateStepEnd(base, time.Hour); !got.Equal(time.Date(2026, 11, 12, 12, 0, 0, 0, time.Local)) {
		t.Fatalf("GetForwardTwoMigrateStepEnd(10:20, 1h) = %v, want 12:00", got)
	}
	if got := GetForwardTwoMigrateStepEnd(base, 30*time.Minute); !got.Equal(time.Date(2026, 11, 12, 11, 0, 0, 0, time.Local)) {
		t.Fatalf("GetForwardTwoMigrateStepEnd(10:20, 30m) = %v, want 11:00", got)
	}
}

func Test_GetMigratorLockKey_DistinctPerWindow(t *testing.T) {
	w1 := time.Date(2026, 11, 12, 11, 0, 0, 0, time.Local)
	w2 := time.Date(2026, 11, 12, 11, 30, 0, 0, time.Local)
	if GetMigratorLockKey(w1) == GetMigratorLockKey(w2) {
		t.Fatalf("sub-hour windows must not share a lock key: %s", GetMigratorLockKey(w1))
	}
}

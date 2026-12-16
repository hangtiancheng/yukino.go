package time_wheel

import (
	"container/list"
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	time_wheel_http "github.com/hangtiancheng/yukino.go/components/time_wheel/pkg/http"
	"github.com/hangtiancheng/yukino.go/components/time_wheel/pkg/redis"
)

func Test_timeWheel(t *testing.T) {
	timeWheel := NewTimeWheel(10, 100*time.Millisecond)
	defer timeWheel.Stop()

	fired := make(chan string, 4)
	timeWheel.AddTask("test1", func() { fired <- "test1" }, time.Now().Add(300*time.Millisecond))
	timeWheel.AddTask("test2", func() { fired <- "test2" }, time.Now().Add(2*time.Second))
	timeWheel.AddTask("test2", func() { fired <- "test2" }, time.Now().Add(500*time.Millisecond))

	deadline := time.After(3 * time.Second)
	for i := 0; i < 2; i++ {
		select {
		case key := <-fired:
			want := "test1"
			if i == 1 {
				want = "test2"
			}
			if key != want {
				t.Fatalf("fired task %d = %s, want %s", i+1, key, want)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for firing %d", i+1)
		}
	}

	select {
	case key := <-fired:
		t.Fatalf("replaced task fired unexpectedly: %s", key)
	case <-time.After(2 * time.Second):
	}
}

func Test_TimeWheel_RemoveTask(t *testing.T) {
	timeWheel := NewTimeWheel(10, 50*time.Millisecond)
	defer timeWheel.Stop()

	fired := make(chan string, 2)
	timeWheel.AddTask("doomed", func() { fired <- "doomed" }, time.Now().Add(200*time.Millisecond))
	timeWheel.RemoveTask("doomed")
	timeWheel.RemoveTask("never-added")

	select {
	case key := <-fired:
		t.Fatalf("task %s fired after removal", key)
	case <-time.After(1 * time.Second):
	}
}

func Test_TimeWheel_PastExecuteAt(t *testing.T) {
	timeWheel := NewTimeWheel(10, 50*time.Millisecond)
	defer timeWheel.Stop()

	fired := make(chan string, 2)
	timeWheel.AddTask("past", func() { fired <- "past" }, time.Now().Add(-time.Hour))

	select {
	case key := <-fired:
		if key != "past" {
			t.Fatalf("fired task = %s, want past", key)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("past-due task did not fire; the wheel likely panicked")
	}

	timeWheel.AddTask("after", func() { fired <- "after" }, time.Now().Add(100*time.Millisecond))
	select {
	case key := <-fired:
		if key != "after" {
			t.Fatalf("fired task = %s, want after", key)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wheel stopped working after a past-due task")
	}
}

func Test_TimeWheel_ConcurrentAddRemove(t *testing.T) {
	timeWheel := NewTimeWheel(10, 10*time.Millisecond)
	defer timeWheel.Stop()

	const workers = 8
	const ops = 200
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < ops; i++ {
				key := fmt.Sprintf("k%d", (w*7+i)%16)
				if i%3 == 2 {
					timeWheel.RemoveTask(key)
					continue
				}
				timeWheel.AddTask(key, func() {}, time.Now().Add(time.Duration(i%7)*10*time.Millisecond))
			}
		}(w)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent AddTask/RemoveTask deadlocked")
	}
}

func Test_TimeWheel_StopThenAddDoesNotBlock(t *testing.T) {
	timeWheel := NewTimeWheel(10, 10*time.Millisecond)
	timeWheel.Stop()
	timeWheel.Stop()

	done := make(chan struct{})
	go func() {
		defer close(done)
		timeWheel.AddTask("x", func() {}, time.Now().Add(time.Second))
		timeWheel.RemoveTask("x")
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("AddTask/RemoveTask blocked after Stop")
	}
}

func Test_TimeWheel_StopReleasesGoroutines(t *testing.T) {
	time.Sleep(200 * time.Millisecond)
	before := runtime.NumGoroutine()

	for i := 0; i < 5; i++ {
		timeWheel := NewTimeWheel(10, 10*time.Millisecond)
		timeWheel.AddTask(fmt.Sprintf("k%d", i), func() {}, time.Now().Add(time.Hour))
		timeWheel.Stop()
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("goroutines leaked after Stop: before=%d, after=%d", before, runtime.NumGoroutine())
}

const (
	network  = "tcp"
	address  = "please fill in redis address"
	password = "please fill in redis password"
)

var (
	callbackURL    = "please fill in callback url"
	callbackMethod = "POST"
	callbackReq    any
	callbackHeader map[string]string
)

func Test_RedisDelayQueue(t *testing.T) {
	if address == "please fill in redis address" || callbackURL == "please fill in callback url" {
		t.Skip("fill in the redis/callback constants at the top of this file to run this integration test")
	}

	delayQueue := NewRedisDelayQueue(
		redis.NewClient(network, address, password),
		time_wheel_http.NewClient(),
	)
	defer delayQueue.Stop()

	ctx := context.Background()
	if err := delayQueue.AddTask(ctx, "test1", &RedisDelayTask{
		CallbackURL: callbackURL,
		Method:      callbackMethod,
		Req:         callbackReq,
		Header:      callbackHeader,
	}, time.Now().Add(time.Second)); err != nil {
		t.Error(err)
		return
	}

	if err := delayQueue.AddTask(ctx, "test2", &RedisDelayTask{
		CallbackURL: callbackURL,
		Method:      callbackMethod,
		Req:         callbackReq,
		Header:      callbackHeader,
	}, time.Now().Add(4*time.Second)); err != nil {
		t.Error(err)
		return
	}

	if err := delayQueue.RemoveTask(ctx, "test2", time.Now().Add(4*time.Second)); err != nil {
		t.Error(err)
		return
	}

	<-time.After(5 * time.Second)
	t.Log("ok")
}

func TestWheelCatchesUpDroppedTicks(t *testing.T) {
	start := time.Unix(100, 0)
	w := &TimeWheel{interval: time.Second, nextTick: start, slots: []*list.List{list.New(), list.New()}, keyToETask: make(map[string]*list.Element)}
	fired := make(chan string, 2)
	for key, delay := range map[string]time.Duration{"due": 3 * time.Second, "later": 6 * time.Second} {
		w.addTask(&taskElement{key: key, executeAt: start.Add(delay), task: func() { fired <- key }})
	}
	w.tick(start.Add(5 * time.Second))
	w.taskWG.Wait()
	if len(fired) != 1 || <-fired != "due" {
		t.Fatal("missed a due task or dispatched a future task")
	}
	w.tick(start.Add(6 * time.Second))
	w.taskWG.Wait()
	if len(fired) != 1 || <-fired != "later" {
		t.Fatal("future task was delayed")
	}
}

func TestTaskScoreRetainsSubsecondDeadline(t *testing.T) {
	now := time.Unix(1700000000, 100000000)
	deadline := now.Add(500 * time.Millisecond)
	if taskScore(now) >= taskScore(deadline) || taskScore(deadline) >= float64(now.Unix()+1) {
		t.Fatalf("invalid scores %v, %v", taskScore(now), taskScore(deadline))
	}
}

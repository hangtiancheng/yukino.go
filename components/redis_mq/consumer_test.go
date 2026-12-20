package redis_mq

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/components/redis_mq/redis"
	goredis "github.com/redis/go-redis/v9"
)

func newManualConsumer(t *testing.T, client *redis.Client, cb MsgCallback, opts ...ConsumerOption) *Consumer {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	c := &Consumer{
		client:       client,
		ctx:          ctx,
		stop:         stop,
		done:         make(chan struct{}),
		callbackFunc: cb,
		topic:        "test_topic",
		groupID:      "test_group",
		consumerID:   "test_consumer",
		failureCnts:  make(map[redis.MsgEntity]int),
		opts:         &ConsumerOptions{},
	}
	for _, opt := range opts {
		opt(c.opts)
	}
	repairConsumer(c.opts)
	return c
}

func TestNewConsumerParamErrors(t *testing.T) {
	client := redis.NewClient("tcp", "127.0.0.1:1", "")
	defer client.Close()
	cb := func(ctx context.Context, msg *redis.MsgEntity) error { return nil }

	if c, err := NewConsumer(client, "t", "g", "c", nil); err == nil || c != nil {
		t.Fatalf("nil callback must be rejected, got consumer=%v err=%v", c, err)
	}
	if c, err := NewConsumer(nil, "t", "g", "c", cb); err == nil || c != nil {
		t.Fatalf("nil client must be rejected, got consumer=%v err=%v", c, err)
	}
	if c, err := NewConsumer(client, "", "g", "c", cb); err == nil || c != nil {
		t.Fatalf("empty topic must be rejected, got consumer=%v err=%v", c, err)
	}
}

func TestConsumerHandlerMsgsCountsFailures(t *testing.T) {
	c := &Consumer{
		callbackFunc: func(ctx context.Context, msg *redis.MsgEntity) error {
			return errors.New("boom")
		},
		failureCnts: make(map[redis.MsgEntity]int),
	}
	msg := &redis.MsgEntity{MsgID: "1-1", Key: "k", Val: "v"}

	c.handlerMsgs(context.Background(), []*redis.MsgEntity{msg})

	if got := c.failureCnts[*msg]; got != 1 {
		t.Fatalf("failure count = %d, want 1", got)
	}
}

func TestConsumerRunAcksProcessedMessages(t *testing.T) {
	f := newFakeRedis(t)
	msg := &redis.MsgEntity{MsgID: "1-1", Key: "k", Val: "v"}
	f.setNewMsg(msg, true)

	got := make(chan *redis.MsgEntity, 1)
	c := newManualConsumer(t, f.client(), func(ctx context.Context, m *redis.MsgEntity) error {
		select {
		case got <- m:
		default:
		}
		return nil
	})

	done := make(chan struct{})
	go func() {
		c.run()
		close(done)
	}()
	defer c.Stop()

	select {
	case m := <-got:
		if m.MsgID != msg.MsgID || m.Key != msg.Key || m.Val != msg.Val {
			t.Fatalf("callback got %+v, want %+v", m, msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("callback was never invoked")
	}

	waitForAck(t, f, msg.MsgID)

	c.Stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not exit after Stop")
	}

	if len(c.failureCnts) != 0 {
		t.Fatalf("failureCnts = %v, want empty after ack", c.failureCnts)
	}
}

func TestConsumerRunDeadLettersAfterMaxRetries(t *testing.T) {
	f := newFakeRedis(t)
	msg := &redis.MsgEntity{MsgID: "2-1", Key: "k", Val: "poison"}
	f.setNewMsg(msg, false)

	mb := newRecordMailbox(nil)
	c := newManualConsumer(t, f.client(),
		func(ctx context.Context, m *redis.MsgEntity) error { return errors.New("boom") },
		func(o *ConsumerOptions) { o.maxRetryLimit = 2 },
		func(o *ConsumerOptions) { o.deadLetterMailbox = mb },
	)

	done := make(chan struct{})
	go func() {
		c.run()
		close(done)
	}()
	defer c.Stop()

	select {
	case <-mb.first:
	case <-time.After(3 * time.Second):
		t.Fatal("dead letter was never delivered")
	}

	waitForAck(t, f, msg.MsgID)

	c.Stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not exit after Stop")
	}

	delivered := mb.delivered()
	if len(delivered) == 0 || delivered[0].MsgID != msg.MsgID {
		t.Fatalf("delivered = %+v, want msg %s", delivered, msg.MsgID)
	}
}

func TestConsumerDeliverFailureSkipsAck(t *testing.T) {
	f := newFakeRedis(t)
	msg := &redis.MsgEntity{MsgID: "3-1", Key: "k", Val: "poison"}
	f.setNewMsg(msg, false)

	mb := newRecordMailbox(errors.New("mailbox down"))
	c := newManualConsumer(t, f.client(),
		func(ctx context.Context, m *redis.MsgEntity) error { return errors.New("boom") },
		func(o *ConsumerOptions) { o.maxRetryLimit = 1 },
		func(o *ConsumerOptions) { o.deadLetterMailbox = mb },
	)

	done := make(chan struct{})
	go func() {
		c.run()
		close(done)
	}()
	defer c.Stop()

	select {
	case <-mb.first:
	case <-time.After(3 * time.Second):
		t.Fatal("dead letter delivery was never attempted")
	}

	c.Stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not exit after Stop")
	}

	if ids := f.ackedIDs(); len(ids) != 0 {
		t.Fatalf("acked ids = %v, want none after failed dead letter delivery", ids)
	}
	if _, ok := c.failureCnts[*msg]; !ok {
		t.Fatalf("msg %+v missing from failureCnts, it must be retried", msg)
	}
}

func TestConsumerStopConcurrent(t *testing.T) {
	f := newFakeRedis(t)
	c := newManualConsumer(t, f.client(),
		func(ctx context.Context, m *redis.MsgEntity) error { return nil })

	done := make(chan struct{})
	go func() {
		c.run()
		close(done)
	}()
	defer c.Stop()

	time.Sleep(100 * time.Millisecond)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Stop()
		}()
	}
	wg.Wait()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not exit after concurrent Stop calls")
	}
}

func TestNewConsumerRunsAndStops(t *testing.T) {
	f := newFakeRedis(t)
	c, err := NewConsumer(f.client(), "test_topic", "test_group", "test_consumer",
		func(ctx context.Context, m *redis.MsgEntity) error { return nil })
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}

	time.Sleep(150 * time.Millisecond)
	c.Stop()
	time.Sleep(250 * time.Millisecond)
}

func TestProducerSendMsgConcurrent(t *testing.T) {
	f := newFakeRedis(t)
	p := NewProducer(f.client(), WithMsgQueueLen(100))

	const producers, perProducer = 8, 10
	ids := make(chan string, producers*perProducer)

	var wg sync.WaitGroup
	for i := 0; i < producers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perProducer; j++ {
				id, err := p.SendMsg(context.Background(), "test_topic", "k", "v")
				if err != nil {
					t.Errorf("SendMsg: %v", err)
					return
				}
				ids <- id
			}
		}()
	}
	wg.Wait()
	close(ids)

	seen := make(map[string]bool)
	for id := range ids {
		if seen[id] {
			t.Fatalf("duplicated msg id %s", id)
		}
		seen[id] = true
	}
	if len(seen) != producers*perProducer {
		t.Fatalf("sent %d unique ids, want %d", len(seen), producers*perProducer)
	}
	if got := f.xaddCount(); got != producers*perProducer {
		t.Fatalf("xadd count = %d, want %d", got, producers*perProducer)
	}
}

func TestConsumerPanicBecomesRetryableFailure(t *testing.T) {
	c := &Consumer{callbackFunc: func(context.Context, *redis.MsgEntity) error { panic("handler fault") }, failureCnts: make(map[redis.MsgEntity]int)}
	msg := &redis.MsgEntity{MsgID: "9-1", Key: "fault"}
	c.handlerMsgs(context.Background(), []*redis.MsgEntity{msg})
	if c.failureCnts[*msg] != 1 {
		t.Fatal("panic must keep the message retryable")
	}
}

func TestDeadLetterKeepsOriginalMessageAndStopsRetries(t *testing.T) {
	f := newFakeRedis(t)
	mb := newRecordMailbox(errors.New("offline"))
	calls := 0
	c := newManualConsumer(t, f.client(), func(_ context.Context, m *MsgEntity) error {
		calls++
		m.MsgID, m.Val = "wrong", "changed"
		return errors.New("failed")
	}, WithMaxRetryLimit(1), WithDeadLetterMailbox(mb))
	defer c.stop()
	original := redis.MsgEntity{MsgID: "1-0", Key: "key", Val: "value"}
	for range 2 {
		msg := original
		c.handlerMsgs(t.Context(), []*MsgEntity{&msg})
		c.deliverDeadLetter(t.Context())
	}
	if calls != 1 {
		t.Errorf("handler called %d times", calls)
	}
	if got := mb.delivered(); len(got) != 2 || *got[0] != original || *got[1] != original {
		t.Fatalf("wrong dead letters: %+v", got)
	}
}

func TestCancelledBatchDoesNotConsumeRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	c := newManualConsumer(t, nil, func(context.Context, *redis.MsgEntity) error {
		calls++
		cancel()
		return errors.New("failed")
	})
	defer c.stop()
	c.handlerMsgs(ctx, []*redis.MsgEntity{{MsgID: "1-0"}, {MsgID: "2-0"}})
	if calls != 1 || c.failureCounts["2-0"] != 0 {
		t.Fatalf("calls=%d failures=%v", calls, c.failureCounts)
	}
}

func TestRedisPendingAdvancesPastUnackedMessage(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("set REDIS_TEST_ADDR to test against Redis")
	}
	client := goredis.NewClient(&goredis.Options{Addr: addr})
	defer client.Close()
	c := newManualConsumer(t, redis.NewUniversalClient(client), nil)
	defer c.stop()
	c.topic = t.TempDir()
	ctx := t.Context()
	defer client.Del(ctx, c.topic)
	if err := c.client.XGroupCreate(ctx, c.topic, c.groupID); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"one", "two"} {
		if _, err := c.client.XADD(ctx, c.topic, 10, "k", v); err != nil {
			t.Fatal(err)
		}
		if msgs, err := c.receive(); err != nil || len(msgs) != 1 {
			t.Fatalf("receive: %v, %v", msgs, err)
		}
	}
	for _, want := range []string{"one", "two", "", "one"} {
		msgs, err := c.receivePending()
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(msgs) == 0 {
			continue
		}
		if len(msgs) != 1 || msgs[0].Val != want {
			t.Fatalf("want %q, got %+v", want, msgs)
		}
	}

	// Redis keeps a pending ID with a nil payload after its stream entry is deleted.
	if err := client.XDel(ctx, c.topic, c.pendingCursor).Err(); err != nil {
		t.Fatal(err)
	}
	c.pendingCursor = ""
	if msgs, err := c.receivePending(); err != nil || len(msgs) != 0 {
		t.Fatalf("deleted pending message delivered: %v %v", msgs, err)
	}
	if msgs, err := c.receivePending(); err != nil || len(msgs) != 1 || msgs[0].Val != "two" {
		t.Fatalf("remaining message: %v %v", msgs, err)
	}
}

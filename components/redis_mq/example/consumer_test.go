package example

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/components/redis_mq"
	"github.com/hangtiancheng/yukino.go/components/redis_mq/redis"
)

var (
	network       = "tcp"
	address       = os.Getenv("REDIS_TEST_ADDR")
	password      = os.Getenv("REDIS_TEST_PASSWORD")
	topic         = fmt.Sprintf("mq:example:%d", os.Getpid())
	consumerGroup = "workers"
	consumerID    = "worker"
)

type DemoDeadLetterMailbox struct {
	do func(msg *redis.MsgEntity)
}

func NewDemoDeadLetterMailbox(do func(msg *redis.MsgEntity)) *DemoDeadLetterMailbox {
	return &DemoDeadLetterMailbox{
		do: do,
	}
}

func (d *DemoDeadLetterMailbox) Deliver(ctx context.Context, msg *redis.MsgEntity) error {
	d.do(msg)
	return nil
}

func skipWithoutRedis(t *testing.T) {
	t.Helper()
	if address == "" {
		t.Skip("set REDIS_TEST_ADDR to run this test")
	}
}

func Test_Consumer(t *testing.T) {
	skipWithoutRedis(t)
	client := redis.NewClient(network, address, password)
	defer client.Close()

	topic := topic + ":consumer"
	defer client.Del(context.Background(), topic)
	received := make(chan string, 1)
	callbackFunc := func(ctx context.Context, msg *redis.MsgEntity) error {
		select {
		case received <- msg.MsgID:
		default:
		}
		return nil
	}

	demoDeadLetterMailbox := NewDemoDeadLetterMailbox(func(msg *redis.MsgEntity) {
		t.Logf("receive dead letter, msg id: %s, msg key: %s, msg val: %s", msg.MsgID, msg.Key, msg.Val)
	})

	consumer, err := redis_mq.NewConsumer(client, topic, consumerGroup, consumerID, callbackFunc,
		redis_mq.WithMaxRetryLimit(2),
		redis_mq.WithReceiveTimeout(2*time.Second),
		redis_mq.WithDeadLetterMailbox(demoDeadLetterMailbox))
	if err != nil {
		t.Error(err)
		return
	}
	defer consumer.Stop()

	id, err := client.XADD(t.Context(), topic, 10, "key", "value")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got != id {
			t.Fatalf("received %q, want %q", got, id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("delivery timed out")
	}
}

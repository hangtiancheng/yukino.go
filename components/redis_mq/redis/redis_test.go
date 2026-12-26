package redis

import (
	"fmt"
	"os"
	"testing"
)

var (
	network  = "tcp"
	address  = os.Getenv("REDIS_TEST_ADDR")
	password = os.Getenv("REDIS_TEST_PASSWORD")
)

func skipWithoutRedis(t *testing.T) {
	t.Helper()
	if address == "" {
		t.Skip("set REDIS_TEST_ADDR to run this test")
	}
}

func TestPendingUntilAcknowledged(t *testing.T) {
	skipWithoutRedis(t)
	client := NewClient(network, address, password)
	defer client.Close()
	topic := fmt.Sprintf("mq:pending:%d", os.Getpid())
	ctx := t.Context()
	defer client.Del(ctx, topic)
	if err := client.XGroupCreate(ctx, topic, "group"); err != nil {
		t.Fatal(err)
	}
	id, err := client.XADD(ctx, topic, 10, "key", "value")
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := client.XReadGroup(ctx, "group", "worker", topic, 1000)
	if err != nil || len(msgs) != 1 || msgs[0].MsgID != id {
		t.Fatalf("delivery: %v, %v", msgs, err)
	}
	msgs, err = client.XReadGroupPending(ctx, "group", "worker", topic)
	if err != nil || len(msgs) != 1 || msgs[0].MsgID != id {
		t.Fatalf("pending: %v, %v", msgs, err)
	}
	if err = client.XACK(ctx, topic, "group", id); err != nil {
		t.Fatal(err)
	}
	msgs, err = client.XReadGroupPending(ctx, "group", "worker", topic)
	if err != nil || len(msgs) != 0 {
		t.Fatalf("after ack: %v, %v", msgs, err)
	}
}

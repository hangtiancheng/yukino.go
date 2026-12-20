package time_wheel

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/hangtiancheng/yukino.go/components/time_wheel/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
)

type claimClient struct{ goredis.UniversalClient }

func (claimClient) Eval(context.Context, string, []string, ...any) *goredis.Cmd {
	return goredis.NewCmdResult([]any{`{"key":"bad","header":{"name":42}}`, `{"key":"good","method":"GET","callback_url":"http://localhost/"}`}, nil)
}

func TestClaimSkipsInvalidTask(t *testing.T) {
	queue := RedisDelayQueue{redisClient: redis.NewUniversalClient(claimClient{})}
	tasks, err := queue.getExecutableTasks(t.Context())
	if err != nil || len(tasks) != 1 || tasks[0].Key != "good" {
		t.Fatalf("tasks=%v err=%v", tasks, err)
	}
	if queue.addTaskPreCheck(&RedisDelayTask{Method: http.MethodGet, CallbackURL: "https:///invalid"}) == nil {
		t.Fatal("accepted callback without a host")
	}
}

func TestRedisClaimChecksIndex(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("set REDIS_TEST_ADDR to test against Redis")
	}
	client := goredis.NewClient(&goredis.Options{Addr: addr})
	defer client.Close()
	ctx := t.Context()
	queue, index := t.TempDir()+"{wheel}:queue", t.TempDir()+"{wheel}:index"
	defer client.Del(ctx, queue, index)
	const active = `{"key":"active"}`
	const updated = `{"key":"updated","req":1}`
	if err := client.HSet(ctx, index, "active", active, "updated", updated).Err(); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{active, "bad-json", `{"key":"deleted"}`, `{"key":"updated"}`} {
		if err := client.ZAdd(ctx, queue, goredis.Z{Score: 1, Member: raw}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := client.Eval(ctx, LuaZrangeTasks, []string{queue, index}, 2).StringSlice()
	if err != nil || len(tasks) != 1 || tasks[0] != active {
		t.Fatalf("tasks=%v err=%v", tasks, err)
	}
	if client.ZCard(ctx, queue).Val() != 0 || client.HLen(ctx, index).Val() != 1 || client.HGet(ctx, index, "updated").Val() != updated {
		t.Fatal("invalid queue or index after claim")
	}
}

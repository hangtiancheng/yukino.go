package redis

import (
	"errors"
	"testing"
)

func TestSortedSetLookups(t *testing.T) {
	client := startRedisServer(t)
	ctx := t.Context()
	for score, value := range map[int64]string{-3: "a", 1: "b", 5: "c"} {
		if err := client.ZAdd(ctx, "scores", score, value); err != nil {
			t.Fatal(err)
		}
	}
	matches, err := client.ZRangeByScore(ctx, "scores", 1, 1)
	if err != nil || len(matches) != 1 || matches[0].Val != "b" {
		t.Fatalf("exact range: %v, %v", matches, err)
	}
	for _, tc := range []struct {
		name, want string
		lookup     func() (*ScoreEntity, error)
	}{
		{"ceiling", "c", func() (*ScoreEntity, error) { return client.Ceiling(ctx, "scores", 3) }},
		{"floor", "a", func() (*ScoreEntity, error) { return client.Floor(ctx, "scores", 0) }},
		{"first", "a", func() (*ScoreEntity, error) { return client.FirstOrLast(ctx, "scores", true) }},
		{"last", "c", func() (*ScoreEntity, error) { return client.FirstOrLast(ctx, "scores", false) }},
	} {
		row, err := tc.lookup()
		if err != nil || row == nil || row.Val != tc.want {
			t.Errorf("%s = %v, %v", tc.name, row, err)
		}
	}
	if _, err := client.Floor(ctx, "scores", -4); !errors.Is(err, ErrScoreNotExist) {
		t.Errorf("floor below minimum: %v", err)
	}
}

func TestHashFields(t *testing.T) {
	client := startRedisServer(t)
	ctx := t.Context()
	if err := client.HSet(ctx, "fields", "node", "host"); err != nil {
		t.Fatal(err)
	}
	fields, err := client.HGetAll(ctx, "fields")
	if err != nil || len(fields) != 1 || fields["node"] != "host" {
		t.Fatalf("fields: %v, %v", fields, err)
	}
}

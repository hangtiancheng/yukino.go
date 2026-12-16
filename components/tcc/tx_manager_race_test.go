package tcc

import (
	"context"
	"math/rand"
	"strconv"
	"sync"
	"testing"
	"time"
)

func Test_tx_manager_transaction_concurrent_with_monitor(t *testing.T) {
	txManager := NewTXManager(newMockTXStore(), WithMonitorTick(5*time.Millisecond))
	defer txManager.Stop()

	componentsCnt := 10
	for i := range componentsCnt {
		componentID := strconv.Itoa(i)
		if err := txManager.Register(newMockComponent(componentID)); err != nil {
			t.Error(err)
			return
		}
	}

	ctx := context.Background()
	concurrentTXs := 50
	componentReqCnt := 3
	var wg sync.WaitGroup
	for range concurrentTXs {
		wg.Go(func() {
			randInst := rand.New(rand.NewSource(time.Now().UnixNano()))
			componentSet := make(map[string]struct{}, componentReqCnt)
			for len(componentSet) < componentReqCnt {
				componentSet[strconv.Itoa(randInst.Intn(componentsCnt))] = struct{}{}
			}

			componentReqs := make([]*RequestEntity, 0, componentReqCnt)
			for componentID := range componentSet {
				componentReqs = append(componentReqs, &RequestEntity{
					ComponentID: componentID,
				})
			}

			txid, ok, err := txManager.Transaction(ctx, componentReqs...)
			if err != nil {
				t.Error(err)
				return
			}
			if !ok {
				t.Error("expected true, got false")
				return
			}
			tx, err := txManager.txStore.GetTX(ctx, txid)
			if err != nil {
				t.Error(err)
				return
			}
			if tx.Status != TXSuccessful {
				t.Errorf("expected %s, got %s", TXSuccessful, tx.Status)
			}
		})
	}

	wg.Wait()
}

func Test_tx_manager_transaction_mixed_slow_try(t *testing.T) {
	txManager := NewTXManager(newMockTXStore(), WithMonitorTick(time.Second))
	defer txManager.Stop()

	fast := &mockComponent{id: "fast", statusMachine: make(map[string]Status)}
	slow := &mockComponent{id: "slow", statusMachine: make(map[string]Status)}
	if err := txManager.Register(fast); err != nil {
		t.Error(err)
		return
	}
	if err := txManager.Register(slow); err != nil {
		t.Error(err)
		return
	}

	ctx := context.Background()
	txid, ok, err := txManager.Transaction(ctx,
		&RequestEntity{ComponentID: "fast"},
		&RequestEntity{ComponentID: "slow", Request: map[string]any{
			"hanging_flag": true,
		}},
	)
	if err != nil {
		t.Error(err)
		return
	}
	if ok {
		t.Error("expected false, got true")
	}
	tx, err := txManager.txStore.GetTX(ctx, txid)
	if err != nil {
		t.Error(err)
		return
	}
	if tx.Status != TXFailure {
		t.Errorf("expected %s, got %s", TXFailure, tx.Status)
	}
	if got := fast.statusMachine[txid]; got != StatusCanceled {
		t.Errorf("expected %s, got %s", StatusCanceled, got)
	}
}

func Test_tx_manager_transaction_invalid_args(t *testing.T) {
	txManager := NewTXManager(newMockTXStore())
	defer txManager.Stop()

	ctx := context.Background()
	if _, _, err := txManager.Transaction(ctx); err == nil {
		t.Error("expected error for empty reqs, got nil")
	}

	if err := txManager.Register(newMockComponent("dup")); err != nil {
		t.Error(err)
		return
	}
	if _, _, err := txManager.Transaction(ctx,
		&RequestEntity{ComponentID: "dup"},
		&RequestEntity{ComponentID: "dup"},
	); err == nil {
		t.Error("expected error for repeated component, got nil")
	}
	if _, _, err := txManager.Transaction(ctx,
		&RequestEntity{ComponentID: "missing"},
	); err == nil {
		t.Error("expected error for missing component, got nil")
	}
}

func Test_registryCenter_concurrent_register_and_get(t *testing.T) {
	rc := newRegistryCenter()

	const (
		goroutines = 100
		components = 10
	)
	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Go(func() {
			componentID := strconv.Itoa(i % components)
			_ = rc.register(newMockComponent(componentID))
			_, _ = rc.getComponents(componentID)
		})
	}
	wg.Wait()

	for i := range components {
		componentsByID, err := rc.getComponents(strconv.Itoa(i))
		if err != nil {
			t.Error(err)
			return
		}
		if len(componentsByID) != 1 {
			t.Errorf("expected 1 component for id %d, got %d", i, len(componentsByID))
		}
	}
	if _, err := rc.getComponents("missing"); err == nil {
		t.Error("expected error for missing component, got nil")
	}
}

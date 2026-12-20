package tcc

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type mockTXStore struct {
	mutex sync.Mutex
	txs   map[string]*Transaction
}

func newMockTXStore() TXStore {
	return &mockTXStore{
		txs: make(map[string]*Transaction),
	}
}

func (m *mockTXStore) CreateTX(ctx context.Context, components ...TCCComponent) (string, error) {
	txid := uuid.NewString()
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if _, ok := m.txs[txid]; ok {
		return "", fmt.Errorf("repeat txid: %s", txid)
	}

	componentTryEntities := make([]*ComponentTryEntity, 0, len(components))
	for _, component := range components {
		componentTryEntities = append(componentTryEntities, &ComponentTryEntity{
			ComponentID: component.ID(),
			TryStatus:   TryHanging,
		})
	}

	m.txs[txid] = &Transaction{
		TXID:       txid,
		Status:     TXHanging,
		CreatedAt:  time.Now(),
		Components: componentTryEntities,
	}

	return txid, nil
}

func (m *mockTXStore) TXUpdate(ctx context.Context, txID string, componentID string, accept bool) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	tx, ok := m.txs[txID]
	if !ok {
		return fmt.Errorf("[TXUpdate]invalid txid: %s", txID)
	}
	for _, component := range tx.Components {
		if component.ComponentID != componentID {
			continue
		}
		if component.TryStatus != TryHanging {
			return fmt.Errorf("invalid component status: %s, componentId: %s, txId: %s", component.TryStatus, componentID, txID)
		}
		if accept {
			component.TryStatus = TrySuccessful
		} else {
			component.TryStatus = TryFailure
		}
		return nil
	}
	return fmt.Errorf("[TXUpdate]invalid component id: %s for txid: %s", componentID, txID)
}

func (m *mockTXStore) TXSubmit(ctx context.Context, txID string, success bool) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	tx, ok := m.txs[txID]
	if !ok {
		return fmt.Errorf("[TXSubmit]invalid txid: %s", txID)
	}
	if success {
		if tx.Status != TXHanging && tx.Status != TXSuccessful {
			return fmt.Errorf("invalid txstatus: %s, txid: %s", tx.Status, txID)
		}
		tx.Status = TXSuccessful
	} else {
		if tx.Status != TXHanging && tx.Status != TXFailure {
			return fmt.Errorf("invalid txstatus: %s, txid: %s", tx.Status, txID)
		}
		tx.Status = TXFailure
	}
	return nil
}

func copyTransaction(tx *Transaction) *Transaction {
	components := make([]*ComponentTryEntity, 0, len(tx.Components))
	for _, component := range tx.Components {
		components = append(components, &ComponentTryEntity{
			ComponentID: component.ComponentID,
			TryStatus:   component.TryStatus,
		})
	}
	return &Transaction{
		TXID:       tx.TXID,
		Status:     tx.Status,
		CreatedAt:  tx.CreatedAt,
		Components: components,
	}
}

func (m *mockTXStore) GetHangingTXs(ctx context.Context) ([]*Transaction, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	var hangingTXs []*Transaction
	for _, tx := range m.txs {
		if tx.Status != TXHanging {
			continue
		}
		hangingTXs = append(hangingTXs, copyTransaction(tx))
	}
	return hangingTXs, nil
}

func (m *mockTXStore) GetTX(ctx context.Context, txID string) (*Transaction, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	tx, ok := m.txs[txID]
	if !ok {
		return nil, fmt.Errorf("[GetTX]invalid txid: %s", txID)
	}
	return copyTransaction(tx), nil
}

func (m *mockTXStore) Lock(ctx context.Context, expireDuration time.Duration) error {
	return nil
}

func (m *mockTXStore) Unlock(ctx context.Context) error {
	return nil
}

type Status string

const (
	StatusTried     = "tried"
	StatusConfirmed = "confirmed"
	StatusCanceled  = "canceled"
)

type mockComponent struct {
	id            string
	mutex         sync.Mutex
	statusMachine map[string]Status
}

func newMockComponent(id string) TCCComponent {
	return &mockComponent{
		id:            id,
		statusMachine: make(map[string]Status),
	}
}

func (m *mockComponent) ID() string {
	return m.id
}

func (m *mockComponent) Try(ctx context.Context, req *TCCReq) (*TCCResp, error) {
	resp := TCCResp{
		ComponentID: m.id,
		TXID:        req.TXID,
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.statusMachine[req.TXID] == StatusCanceled {
		return &resp, nil
	}

	if req.Data["reject_flag"] == true {
		m.statusMachine[req.TXID] = StatusCanceled
		return &resp, nil
	}

	if req.Data["hanging_flag"] == true {
		<-time.After(time.Second)
		return &resp, nil
	}

	if m.statusMachine[req.TXID] != StatusConfirmed {
		m.statusMachine[req.TXID] = StatusTried
	}

	resp.ACK = true
	return &resp, nil
}

func (m *mockComponent) Confirm(ctx context.Context, txID string) (*TCCResp, error) {
	resp := TCCResp{
		ComponentID: m.id,
		TXID:        txID,
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.statusMachine[txID] != StatusTried && m.statusMachine[txID] != StatusConfirmed {
		return &resp, nil
	}

	resp.ACK = true
	m.statusMachine[txID] = StatusConfirmed
	return &resp, nil
}

func (m *mockComponent) Cancel(ctx context.Context, txID string) (*TCCResp, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.statusMachine[txID] == StatusConfirmed {
		return nil, errors.New("invalid status machine: [confirmed] when canceling")
	}

	m.statusMachine[txID] = StatusCanceled
	return &TCCResp{
		ComponentID: m.id,
		ACK:         true,
		TXID:        txID,
	}, nil
}

func Test_tx_manager_transaction_success(t *testing.T) {
	txManager := NewTXManager(newMockTXStore())
	defer txManager.Stop()

	componentsCnt := 5
	componentReqs := make([]*RequestEntity, 0, componentsCnt)
	ctx := context.Background()
	for i := range componentsCnt {
		componentID := strconv.Itoa(i)
		if err := txManager.Register(newMockComponent(componentID)); err != nil {
			t.Error(err)
			return
		}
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
	}
	tx, err := txManager.txStore.GetTX(ctx, txid)
	if err != nil {
		t.Error(err)
		return
	}
	if tx.Status != TXSuccessful {
		t.Errorf("expected %s, got %s", TXSuccessful, tx.Status)
	}
}

func Test_tx_manager_transaction_fail(t *testing.T) {
	txManager := NewTXManager(newMockTXStore())
	defer txManager.Stop()

	componentsCnt := 5
	componentReqs := make([]*RequestEntity, 0, componentsCnt)
	ctx := context.Background()
	for i := range componentsCnt {
		componentID := strconv.Itoa(i)
		if err := txManager.Register(newMockComponent(componentID)); err != nil {
			t.Error(err)
			return
		}
		componentReqs = append(componentReqs, &RequestEntity{
			ComponentID: componentID,
			Request: map[string]any{
				"reject_flag": true,
			},
		})
	}

	txid, ok, err := txManager.Transaction(ctx, componentReqs...)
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
}

func Test_tx_manager_transaction_concurrent(t *testing.T) {
	txManager := NewTXManager(newMockTXStore(), WithMonitorTick(0), WithTimeout(0))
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
	concurrentTXs := 100
	componentReqCnt := 3
	var wg sync.WaitGroup
	for range concurrentTXs {
		wg.Go(func() {
			randInst := rand.New(rand.NewSource(time.Now().UnixNano()))
			componentSet := make(map[string]struct{}, componentReqCnt)
			for len(componentSet) < componentReqCnt {
				componentID := strconv.Itoa(randInst.Intn(componentsCnt))
				componentSet[componentID] = struct{}{}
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

func Test_tx_manager_transaction_advance_progress(t *testing.T) {
	txManager := NewTXManager(newMockTXStore(), WithMonitorTick(100*time.Millisecond))
	defer txManager.Stop()

	componentsCnt := 5
	componentReqs := make([]*RequestEntity, 0, componentsCnt)
	ctx := context.Background()
	for i := range componentsCnt {
		componentID := strconv.Itoa(i)
		if err := txManager.Register(newMockComponent(componentID)); err != nil {
			t.Error(err)
			return
		}
		componentReqs = append(componentReqs, &RequestEntity{
			ComponentID: componentID,
			Request: map[string]any{
				"hanging_flag": true,
			},
		})
	}

	txid, ok, err := txManager.Transaction(ctx, componentReqs...)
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
}

func Test_tx_Manager_backOffTick(t *testing.T) {
	txManager := NewTXManager(newMockTXStore(), WithMonitorTick(time.Second))
	defer txManager.stop()
	got := txManager.backOffTick(time.Second)
	if got != 2*time.Second {
		t.Errorf("expected %v, got %v", 2*time.Second, got)
	}
	got = txManager.backOffTick(got)
	if got != 4*time.Second {
		t.Errorf("expected %v, got %v", 4*time.Second, got)
	}
	got = txManager.backOffTick(got)
	if got != 8*time.Second {
		t.Errorf("expected %v, got %v", 8*time.Second, got)
	}
	got = txManager.backOffTick(got)
	if got != 8*time.Second {
		t.Errorf("expected %v, got %v", 8*time.Second, got)
	}
}

type failingSubmitStore struct {
	TXStore
	err error
}

func (s failingSubmitStore) TXSubmit(context.Context, string, bool) error { return s.err }

func TestTransactionReturnsSubmitFailure(t *testing.T) {
	failure := errors.New("journal unavailable")
	m := NewTXManager(failingSubmitStore{newMockTXStore(), failure})
	defer m.Stop()
	if err := m.Register(newMockComponent("a")); err != nil {
		t.Fatal(err)
	}
	id, ok, err := m.Transaction(t.Context(), &RequestEntity{ComponentID: "a"})
	if id == "" || ok || !errors.Is(err, failure) {
		t.Fatalf("id=%q, committed=%v, err=%v", id, ok, err)
	}
}

func TestRecoveryRejectsInvalidComponents(t *testing.T) {
	m := NewTXManager(newMockTXStore())
	defer m.Stop()
	if _, err := m.advanceProgress(t.Context(), &Transaction{TXID: "x", Components: []*ComponentTryEntity{nil}}); err == nil {
		t.Fatal("expected invalid component error")
	}
}

type incompleteStore struct{ TXStore }

func (s incompleteStore) GetTX(ctx context.Context, id string) (*Transaction, error) {
	tx, err := s.TXStore.GetTX(ctx, id)
	if err == nil {
		tx.Components = tx.Components[:1]
	}
	return tx, err
}
func TestIncompleteRecordCannotCommit(t *testing.T) {
	store := incompleteStore{newMockTXStore()}
	m := NewTXManager(store)
	defer m.Stop()
	for _, id := range []string{"a", "b"} {
		if err := m.Register(newMockComponent(id)); err != nil {
			t.Fatal(err)
		}
	}
	id, ok, err := m.Transaction(t.Context(), &RequestEntity{ComponentID: "a"}, &RequestEntity{ComponentID: "b"})
	tx, getErr := store.TXStore.GetTX(t.Context(), id)
	if err == nil || ok || getErr != nil || tx.Status != TXHanging {
		t.Fatalf("committed=%t err=%v tx=%v", ok, err, tx)
	}
}

type panicTry struct{ TCCComponent }

func (p panicTry) Try(context.Context, *TCCReq) (*TCCResp, error) { panic("try failed") }
func TestPanickingTryIsCancelled(t *testing.T) {
	store := newMockTXStore()
	m := NewTXManager(store)
	defer m.Stop()
	if err := m.Register(panicTry{newMockComponent("a")}); err != nil {
		t.Fatal(err)
	}
	id, ok, err := m.Transaction(t.Context(), &RequestEntity{ComponentID: "a"})
	tx, getErr := store.GetTX(t.Context(), id)
	if ok || getErr != nil || tx.Status != TXFailure {
		t.Fatalf("committed=%t err=%v tx=%v", ok, err, tx)
	}
}

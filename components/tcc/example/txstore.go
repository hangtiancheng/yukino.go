package example

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/hangtiancheng/yukino.go/components/redis_lock"
	"github.com/hangtiancheng/yukino.go/components/tcc"
	example_dao "github.com/hangtiancheng/yukino.go/components/tcc/example/dao"
	"github.com/hangtiancheng/yukino.go/components/tcc/example/pkg"
)

type MockTXStore struct {
	client      RedisClient
	dao         TXRecordDAO
	lockFactory LockFactory
	lockMu      sync.Mutex
	monitorLock Lock
}

func NewMockTXStore(dao TXRecordDAO, client *redis_lock.Client) *MockTXStore {
	return &MockTXStore{
		dao:    dao,
		client: client,
		lockFactory: func(key string, opts ...redis_lock.LockOption) Lock {
			return redis_lock.NewRedisLock(key, client, opts...)
		},
	}
}

func (m *MockTXStore) CreateTX(ctx context.Context, components ...tcc.TCCComponent) (string, error) {
	componentTryStatuses := make(map[string]*example_dao.ComponentTryStatus, len(components))
	for _, component := range components {
		componentTryStatuses[component.ID()] = &example_dao.ComponentTryStatus{
			ComponentID: component.ID(),
			TryStatus:   tcc.TryHanging.String(),
		}
	}

	statusesBody, _ := json.Marshal(componentTryStatuses)
	txID, err := m.dao.CreateTXRecord(ctx, &example_dao.TXRecordPO{
		Status:               tcc.TXHanging.String(),
		ComponentTryStatuses: string(statusesBody),
	})
	if err != nil {
		return "", err
	}

	return strconv.FormatUint(uint64(txID), 10), nil
}

func (m *MockTXStore) TXUpdate(ctx context.Context, txID string, componentID string, accept bool) error {
	parsedID, err := strconv.ParseUint(txID, 10, 64)
	if err != nil {
		return err
	}
	_txID := uint(parsedID)
	status := tcc.TXFailure.String()
	if accept {
		status = tcc.TXSuccessful.String()
	}
	return m.dao.UpdateComponentStatus(ctx, _txID, componentID, status)
}

func (m *MockTXStore) GetHangingTXs(ctx context.Context) ([]*tcc.Transaction, error) {
	records, err := m.dao.GetTXRecords(ctx, example_dao.WithStatus(tcc.TryHanging))
	if err != nil {
		return nil, err
	}

	txs := make([]*tcc.Transaction, 0, len(records))
	for _, record := range records {
		components, err := decodeComponents(record.ComponentTryStatuses)
		if err != nil {
			return nil, err
		}

		txs = append(txs, &tcc.Transaction{
			TXID:       strconv.FormatUint(uint64(record.ID), 10),
			Status:     tcc.TXHanging,
			CreatedAt:  record.CreatedAt,
			Components: components,
		})
	}

	return txs, nil
}

func (m *MockTXStore) Lock(ctx context.Context, expireDuration time.Duration) error {
	m.lockMu.Lock()
	defer m.lockMu.Unlock()
	if m.monitorLock != nil {
		return redis_lock.ErrAlreadyHeld
	}
	if expireDuration <= 0 {
		return errors.New("invalid monitor lock duration")
	}
	seconds := int64((expireDuration-1)/time.Second) + 1
	lock := m.lockFactory(pkg.BuildTXRecordLockKey(), redis_lock.WithExpireSeconds(seconds))
	if err := lock.Lock(ctx); err != nil {
		return err
	}
	m.monitorLock = lock
	return nil
}

func (m *MockTXStore) Unlock(ctx context.Context) error {
	m.lockMu.Lock()
	defer m.lockMu.Unlock()
	lock := m.monitorLock
	if lock == nil {
		return redis_lock.ErrLockLost
	}
	m.monitorLock = nil
	return lock.Unlock(ctx)
}

func (m *MockTXStore) TXSubmit(ctx context.Context, txID string, success bool) error {
	do := func(ctx context.Context, dao example_dao.TXRecordUpdater, record *example_dao.TXRecordPO) error {
		if success {
			if record.Status == tcc.TXFailure.String() {
				return fmt.Errorf("invalid tx status: %s, txid: %s", record.Status, txID)
			}
			record.Status = tcc.TXSuccessful.String()
		} else {
			if record.Status == tcc.TXSuccessful.String() {
				return fmt.Errorf("invalid tx status: %s, txid: %s", record.Status, txID)
			}
			record.Status = tcc.TXFailure.String()
		}
		return dao.UpdateTXRecord(ctx, record)
	}
	parsedID, err := strconv.ParseUint(txID, 10, 64)
	if err != nil {
		return err
	}
	return m.dao.LockAndDo(ctx, uint(parsedID), do)
}

func (m *MockTXStore) GetTX(ctx context.Context, txID string) (*tcc.Transaction, error) {
	parsedID, err := strconv.ParseUint(txID, 10, 64)
	if err != nil {
		return nil, err
	}
	records, err := m.dao.GetTXRecords(ctx, example_dao.WithID(uint(parsedID)))
	if err != nil {
		return nil, err
	}
	if len(records) != 1 {
		return nil, errors.New("get tx failed")
	}

	components, err := decodeComponents(records[0].ComponentTryStatuses)
	if err != nil {
		return nil, err
	}
	return &tcc.Transaction{
		TXID:       txID,
		Status:     tcc.TXStatus(records[0].Status),
		Components: components,
		CreatedAt:  records[0].CreatedAt,
	}, nil
}

type TXRecordDAO interface {
	GetTXRecords(ctx context.Context, opts ...example_dao.QueryOption) ([]*example_dao.TXRecordPO, error)
	CreateTXRecord(ctx context.Context, record *example_dao.TXRecordPO) (uint, error)
	UpdateComponentStatus(ctx context.Context, id uint, componentID string, status string) error
	UpdateTXRecord(ctx context.Context, record *example_dao.TXRecordPO) error
	LockAndDo(ctx context.Context, id uint, do func(ctx context.Context, dao example_dao.TXRecordUpdater, record *example_dao.TXRecordPO) error) error
}

func decodeComponents(raw string) ([]*tcc.ComponentTryEntity, error) {
	var statuses map[string]*example_dao.ComponentTryStatus
	if err := json.Unmarshal([]byte(raw), &statuses); err != nil {
		return nil, err
	}
	if len(statuses) == 0 {
		return nil, errors.New("empty transaction components")
	}
	components := make([]*tcc.ComponentTryEntity, 0, len(statuses))
	for id, item := range statuses {
		if item == nil || id == "" || item.ComponentID != id {
			return nil, errors.New("invalid transaction component")
		}
		components = append(components, &tcc.ComponentTryEntity{ComponentID: id, TryStatus: tcc.ComponentTryStatus(item.TryStatus)})
	}
	return components, nil
}

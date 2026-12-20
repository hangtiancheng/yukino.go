package tcc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hangtiancheng/yukino.go/components/tcc/internal/log"
)

type TXManager struct {
	ctx            context.Context
	stop           context.CancelFunc
	done           chan struct{}
	opts           *Options
	txStore        TXStore
	registryCenter *registryCenter
}

func NewTXManager(txStore TXStore, opts ...Option) *TXManager {
	ctx, cancel := context.WithCancel(context.Background())
	txManager := TXManager{
		opts:           &Options{},
		txStore:        txStore,
		registryCenter: newRegistryCenter(),
		ctx:            ctx,
		stop:           cancel,
		done:           make(chan struct{}),
	}

	for _, opt := range opts {
		if opt != nil {
			opt(txManager.opts)
		}
	}

	repair(txManager.opts)

	if txStore == nil {
		close(txManager.done)
	} else {
		go txManager.run()
	}
	return &txManager
}

func (t *TXManager) Stop() {
	if t == nil || t.stop == nil || t.done == nil {
		return
	}
	t.stop()
	<-t.done
}

func (t *TXManager) Register(component TCCComponent) error {
	if t == nil || t.registryCenter == nil {
		return errors.New("transaction manager is not initialized")
	}
	return t.registryCenter.register(component)
}

func (t *TXManager) Transaction(ctx context.Context, reqs ...*RequestEntity) (string, bool, error) {
	if t == nil || t.opts == nil {
		return "", false, errors.New("transaction manager is not initialized")
	}
	if t.txStore == nil {
		return "", false, errors.New("nil transaction store")
	}
	if ctx == nil {
		return "", false, errors.New("nil transaction context")
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	ctx2, cancel := context.WithTimeout(ctx, t.opts.Timeout)
	defer cancel()

	componentEntities, err := t.getComponents(ctx2, reqs...)
	if err != nil {
		return "", false, err
	}

	txID, err := t.txStore.CreateTX(ctx2, componentEntities.ToComponents()...)
	if err != nil {
		return "", false, err
	}

	committed, err := t.twoPhaseCommit(ctx2, txID, componentEntities)
	return txID, committed, err
}

func (t *TXManager) backOffTick(tick time.Duration) time.Duration {
	tick <<= 1
	if threshold := t.opts.MonitorTick << 3; tick > threshold {
		return threshold
	}
	return tick
}

func (t *TXManager) run() {
	defer close(t.done)
	var tick time.Duration
	var err error
	for {
		if err == nil {
			tick = t.opts.MonitorTick
		} else {
			tick = t.backOffTick(tick)
		}
		select {
		case <-t.ctx.Done():
			return

		case <-time.After(tick):
			monitorCtx, cancel := context.WithTimeout(t.ctx, t.opts.Timeout)
			if err = t.txStore.Lock(monitorCtx, t.opts.Timeout+time.Second); err != nil {
				cancel()
				err = nil
				continue
			}

			var txs []*Transaction
			if txs, err = t.txStore.GetHangingTXs(monitorCtx); err != nil {
				_ = t.txStore.Unlock(context.WithoutCancel(monitorCtx))
				cancel()
				continue
			}

			err = t.batchAdvanceProgress(monitorCtx, txs)
			_ = t.txStore.Unlock(context.WithoutCancel(monitorCtx))
			cancel()
		}
	}
}

func (t *TXManager) batchAdvanceProgress(ctx context.Context, txs []*Transaction) error {
	jobs := make(chan *Transaction)
	errs := make(chan error, len(txs))
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Go(func() {
			for tx := range jobs {
				if _, err := t.advanceProgress(ctx, tx); err != nil {
					errs <- err
				}
			}
		})
	}
	for _, tx := range txs {
		select {
		case jobs <- tx:
		case <-ctx.Done():
		}
	}
	close(jobs)
	workers.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	return ctx.Err()
}

func validateComponents(tx *Transaction, expected ComponentEntities) error {
	seen := make(map[string]bool, len(tx.Components))
	for _, c := range tx.Components {
		if c == nil || c.ComponentID == "" || seen[c.ComponentID] {
			return errors.New("invalid transaction component")
		}
		seen[c.ComponentID] = true
	}
	if expected != nil {
		if len(seen) != len(expected) {
			return errors.New("unexpected transaction component count")
		}
		for _, e := range expected {
			if !seen[e.Component.ID()] {
				return errors.New("unexpected transaction component")
			}
		}
	}
	return nil
}

func callComponent(call func() (*TCCResp, error)) (resp *TCCResp, err error) {
	defer func() {
		if fault := recover(); fault != nil {
			err = fmt.Errorf("component panicked: %v", fault)
		}
	}()
	return call()
}

func (t *TXManager) advanceProgress(ctx context.Context, tx *Transaction) (bool, error) {
	return t.advanceTransaction(ctx, tx, nil)
}

func (t *TXManager) advanceTransaction(ctx context.Context, tx *Transaction, expected ComponentEntities) (bool, error) {
	if tx == nil || tx.TXID == "" || len(tx.Components) == 0 {
		return false, errors.New("invalid transaction")
	}
	if err := validateComponents(tx, expected); err != nil {
		return false, err
	}
	if tx.Status == TXSuccessful || tx.Status == TXFailure {
		return tx.Status == TXSuccessful, nil
	}
	status := tx.getStatus(time.Now().Add(-t.opts.Timeout))
	if status == TXHanging {
		return false, nil
	}

	success := status == TXSuccessful
	for _, component := range tx.Components {
		components, err := t.registryCenter.getComponents(component.ComponentID)
		if err != nil {
			return false, err
		}
		resp, err := callComponent(func() (*TCCResp, error) {
			if success {
				return components[0].Confirm(ctx, tx.TXID)
			}
			return components[0].Cancel(ctx, tx.TXID)
		})
		if err != nil {
			return false, err
		}
		if resp == nil || !resp.ACK || resp.ComponentID != component.ComponentID || resp.TXID != tx.TXID {
			return false, fmt.Errorf("component: %s ack failed", component.ComponentID)
		}
	}

	if err := t.txStore.TXSubmit(ctx, tx.TXID, success); err != nil {
		return false, err
	}
	return success, nil
}

func (t *TXManager) twoPhaseCommit(ctx context.Context, txID string, componentEntities ComponentEntities) (bool, error) {
	tryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	updateErrors := make([]error, len(componentEntities))
	for i, entity := range componentEntities {
		wg.Go(func() {
			id := entity.Component.ID()
			resp, err := callComponent(func() (*TCCResp, error) {
				return entity.Component.Try(tryCtx, &TCCReq{ComponentID: id, TXID: txID, Data: entity.Request})
			})
			accepted := err == nil && tryCtx.Err() == nil && resp != nil && resp.ACK && resp.ComponentID == id && resp.TXID == txID
			if !accepted {
				cancel()
				log.ErrorContextf(ctx, "tx try failed, tx id: %s, component id: %s, err: %v", txID, id, err)
			}
			updateCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), t.opts.Timeout)
			defer stop()
			if err := t.txStore.TXUpdate(updateCtx, txID, id, accepted); err != nil {
				updateErrors[i] = fmt.Errorf("update component %s: %w", id, err)
				cancel()
			}
		})
	}
	wg.Wait()

	// A successful Try does not imply that Confirm or the journal commit succeeded.
	commitCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), t.opts.Timeout)
	defer stop()
	tx, err := t.txStore.GetTX(commitCtx, txID)
	if err == nil && (tx == nil || tx.TXID != txID) {
		err = errors.New("unexpected transaction record")
	}
	var committed bool
	if err == nil {
		committed, err = t.advanceTransaction(commitCtx, tx, componentEntities)
	}
	return committed, errors.Join(errors.Join(updateErrors...), err)
}

func (t *TXManager) getComponents(ctx context.Context, reqs ...*RequestEntity) (ComponentEntities, error) {
	if ctx == nil {
		return nil, errors.New("nil transaction context")
	}
	if len(reqs) == 0 {
		return nil, errors.New("empty task")
	}

	idToReq := make(map[string]*RequestEntity, len(reqs))
	componentIDs := make([]string, 0, len(reqs))
	for _, req := range reqs {
		if req == nil || req.ComponentID == "" {
			return nil, errors.New("invalid component request")
		}
		if _, ok := idToReq[req.ComponentID]; ok {
			return nil, fmt.Errorf("repeat component: %s", req.ComponentID)
		}
		idToReq[req.ComponentID] = req
		componentIDs = append(componentIDs, req.ComponentID)
	}

	components, err := t.registryCenter.getComponents(componentIDs...)
	if err != nil {
		return nil, err
	}
	if len(componentIDs) != len(components) {
		return nil, errors.New("invalid componentIDs ")
	}

	entities := make(ComponentEntities, 0, len(components))
	for _, component := range components {
		entities = append(entities, &ComponentEntity{
			Request:   idToReq[component.ID()].Request,
			Component: component,
		})
	}

	return entities, nil
}

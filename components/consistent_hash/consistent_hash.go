package consistent_hash

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

type ConsistentHash struct {
	hashRing  HashRing
	migrator  Migrator
	encryptor Encryptor
	opts      ConsistentHashOptions
}

type migrationPlan struct {
	from    string
	to      string
	dataSet map[string]struct{}
}

func NewConsistentHash(hashRing HashRing, encryptor Encryptor, migrator Migrator, opts ...ConsistentHashOption) *ConsistentHash {
	ch := ConsistentHash{
		hashRing:  hashRing,
		migrator:  migrator,
		encryptor: encryptor,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&ch.opts)
		}
	}

	repair(&ch.opts)
	return &ch
}

func (c *ConsistentHash) AddNode(ctx context.Context, nodeID string, weight int) error {
	if err := c.checkReady(ctx); err != nil {
		return err
	}
	if c.migrator == nil {
		return errors.New("node changes require a data migrator")
	}
	if nodeID == "" {
		return errors.New("empty node id")
	}
	if err := c.hashRing.Lock(ctx, c.opts.lockExpireSeconds); err != nil {
		return err
	}

	defer func() {
		_ = c.hashRing.Unlock(ctx)
	}()

	nodes, err := c.hashRing.Nodes(ctx)
	if err != nil {
		return err
	}

	for node := range nodes {
		if node == nodeID {
			return errors.New("repeat node")
		}
	}

	weight = c.getValidWeight(weight)
	if c.opts.replicas > int(^uint(0)>>1)/weight {
		return errors.New("virtual node count overflows int")
	}
	replicas := weight * c.opts.replicas
	if replicas > 1<<20 {
		return errors.New("virtual node count exceeds the configured safety limit")
	}
	virtualNodes := make([]struct {
		key   string
		score int32
	}, replicas)
	for i := range replicas {
		nodeKey := c.getRawNodeKey(nodeID, i)
		score, err := c.hashScore(nodeKey)
		if err != nil {
			return err
		}
		virtualNodes[i] = struct {
			key   string
			score int32
		}{key: nodeKey, score: score}
	}
	if err = c.hashRing.AddNodeToReplica(ctx, nodeID, replicas); err != nil {
		return err
	}

	var (
		migrateTasks []migrationPlan
		addedScores  []int32
	)
	for _, virtualNode := range virtualNodes {
		nodeKey, virtualScore := virtualNode.key, virtualNode.score

		if err := c.hashRing.Add(ctx, virtualScore, nodeKey); err != nil {
			return c.rollbackAddNode(ctx, nodeID, addedScores, err)
		}
		addedScores = append(addedScores, virtualScore)

		from, to, dataSet, err := c.migrateIn(ctx, virtualScore, nodeID)
		if err != nil {
			return c.rollbackAddNode(ctx, nodeID, addedScores, err)
		}

		if len(dataSet) == 0 || from == to {
			continue
		}
		migrateTasks = append(migrateTasks, migrationPlan{from: from, to: to, dataSet: dataSet})
	}

	if err := c.batchExecuteMigrator(ctx, migrateTasks); err != nil {
		return c.rollbackAddNode(ctx, nodeID, addedScores, err)
	}
	return nil
}

func (c *ConsistentHash) rollbackAddNode(ctx context.Context, nodeID string, addedScores []int32, cause error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var rollbackErr error
	for i, score := range addedScores {
		rollbackErr = errors.Join(rollbackErr, c.hashRing.Rem(cleanup, score, c.getRawNodeKey(nodeID, i)))
	}
	if rollbackErr == nil {
		rollbackErr = c.hashRing.DeleteNodeToReplica(cleanup, nodeID)
	}
	return errors.Join(fmt.Errorf("add node failed: %w", cause), rollbackErr)
}

func (c *ConsistentHash) RemoveNode(ctx context.Context, nodeID string) error {
	if err := c.checkReady(ctx); err != nil {
		return err
	}
	if c.migrator == nil {
		return errors.New("node changes require a data migrator")
	}
	if nodeID == "" {
		return errors.New("empty node id")
	}
	if err := c.hashRing.Lock(ctx, c.opts.lockExpireSeconds); err != nil {
		return err
	}

	defer func() {
		_ = c.hashRing.Unlock(ctx)
	}()

	nodes, err := c.hashRing.Nodes(ctx)
	if err != nil {
		return err
	}

	var (
		nodeExist bool
		replicas  int
	)
	for node, _replicas := range nodes {
		if node == nodeID {
			nodeExist = true
			replicas = _replicas
			break
		}
	}

	if !nodeExist {
		return errors.New("invalid node id")
	}
	if replicas <= 0 || replicas > 1<<20 {
		return errors.New("invalid virtual node count")
	}
	virtualScores := make([]int32, replicas)
	for i := range replicas {
		score, err := c.hashScore(c.getRawNodeKey(nodeID, i))
		if err != nil {
			return err
		}
		virtualScores[i] = score
	}

	// Compute each arc against the original ring. Removing a virtual node
	// during planning would expand the next arc to include its keys again.
	// The first replica at a score owns its keys. Preserve collision order
	// so rollback restores the same owner, even after a lost Redis reply.
	original := make(map[int32][]string, len(virtualScores))
	for _, score := range virtualScores {
		if _, seen := original[score]; seen {
			continue
		}
		ids, err := c.hashRing.Node(ctx, score)
		if err != nil {
			return err
		}
		original[score] = ids
	}

	tasks, err := c.migrateOut(ctx, nodeID, virtualScores)
	if err != nil {
		return err
	}
	// Stage the ring change under the lock before invoking external migrators.
	// A failed metadata operation can then be retried without moving data twice.
	for i, score := range virtualScores {
		if err = c.hashRing.Rem(ctx, score, c.getRawNodeKey(nodeID, i)); err != nil {
			break
		}
	}
	if err == nil {
		err = c.hashRing.DeleteNodeToReplica(ctx, nodeID)
	}
	if err == nil {
		err = c.batchExecuteMigrator(ctx, tasks)
	}
	if err == nil {
		return nil
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	err = errors.Join(err, c.hashRing.AddNodeToReplica(cleanup, nodeID, replicas))
	for score, ids := range original {
		// Add is idempotent. Reinsert any colliding successors in their original order.
		for i, id := range ids {
			if i > 0 {
				err = errors.Join(err, c.hashRing.Rem(cleanup, score, id))
			}
			err = errors.Join(err, c.hashRing.Add(cleanup, score, id))
		}
	}
	return err
}

func (c *ConsistentHash) runMigration(ctx context.Context, plan migrationPlan) (err error) {
	defer func() {
		if fault := recover(); fault != nil {
			err = fmt.Errorf("migration task panicked: %v", fault)
		}
	}()
	return c.migrator(ctx, cloneDataSet(plan.dataSet), plan.from, plan.to)
}

func (c *ConsistentHash) batchExecuteMigrator(ctx context.Context, tasks []migrationPlan) error {
	taskErrors := make([]error, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Go(func() { taskErrors[i] = c.runMigration(ctx, task) })
	}
	wg.Wait()

	err := errors.Join(taskErrors...)
	indexed := 0
	if err == nil {
		for _, task := range tasks {
			if err = c.transferDataKeys(ctx, task); err != nil {
				break
			}
			indexed++
		}
	}
	if err == nil {
		return nil
	}

	// Restore completed moves while the ring lock is held. A callback that
	// returned an error is responsible for its own partial writes.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	for i, task := range tasks {
		if taskErrors[i] != nil {
			continue
		}
		reverse := migrationPlan{from: task.to, to: task.from, dataSet: task.dataSet}
		if revertErr := c.runMigration(cleanup, reverse); revertErr != nil {
			err = errors.Join(err, fmt.Errorf("undo migration: %w", revertErr))
		}
		if i < indexed {
			err = errors.Join(err, c.transferDataKeys(cleanup, reverse))
		}
	}
	return err
}

func cloneDataSet(dataSet map[string]struct{}) map[string]struct{} {
	cloned := make(map[string]struct{}, len(dataSet))
	for key := range dataSet {
		cloned[key] = struct{}{}
	}
	return cloned
}

func (c *ConsistentHash) transferDataKeys(ctx context.Context, plan migrationPlan) error {
	if err := c.hashRing.DeleteNodeToDataKeys(ctx, plan.from, plan.dataSet); err != nil {
		return fmt.Errorf("remove migrated key index from %q: %w", plan.from, err)
	}
	if err := c.hashRing.AddNodeToDataKeys(ctx, plan.to, plan.dataSet); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		rollbackErr := c.hashRing.AddNodeToDataKeys(cleanup, plan.from, plan.dataSet)
		return errors.Join(fmt.Errorf("add migrated key index to %q: %w", plan.to, err), rollbackErr)
	}
	return nil
}

func (c *ConsistentHash) GetNode(ctx context.Context, dataKey string) (string, error) {
	if err := c.checkReady(ctx); err != nil {
		return "", err
	}
	if dataKey == "" {
		return "", errors.New("empty data key")
	}
	if err := c.hashRing.Lock(ctx, c.opts.lockExpireSeconds); err != nil {
		return "", err
	}

	defer func() {
		_ = c.hashRing.Unlock(ctx)
	}()

	dataScore, err := c.hashScore(dataKey)
	if err != nil {
		return "", err
	}
	ceilingScore, err := c.hashRing.Ceiling(ctx, dataScore)
	if err != nil {
		return "", err
	}

	if ceilingScore == -1 {
		return "", errors.New("no node available")
	}

	nodes, err := c.hashRing.Node(ctx, ceilingScore)
	if err != nil {
		return "", err
	}

	if len(nodes) == 0 {
		return "", errors.New("no node available with empty score")
	}

	nodeID := c.getNodeID(nodes[0])
	if err = c.hashRing.AddNodeToDataKeys(ctx, nodeID, map[string]struct{}{
		dataKey: {},
	}); err != nil {
		return "", err
	}

	return nodeID, nil
}

func (c *ConsistentHash) checkReady(ctx context.Context) error {
	if c == nil || c.hashRing == nil || c.encryptor == nil {
		return errors.New("consistent hash requires a ring and encryptor")
	}
	if ctx == nil {
		return errors.New("nil context")
	}
	return nil
}

func (c *ConsistentHash) hashScore(key string) (int32, error) {
	score := c.encryptor.Encrypt(key)
	if score < 0 || int64(score) >= int64(math.MaxInt32) {
		return 0, fmt.Errorf("hash score for %q is outside [0, MaxInt32): %d", key, score)
	}
	return score, nil
}

func (c *ConsistentHash) getValidWeight(weight int) int {
	if weight <= 0 {
		return 1
	}

	if weight >= 10 {
		return 10
	}

	return weight
}

func (c *ConsistentHash) getRawNodeKey(nodeID string, index int) string {
	return fmt.Sprintf("%s_%d", nodeID, index)
}

func (c *ConsistentHash) getNodeID(rawNodeKey string) string {
	index := strings.LastIndex(rawNodeKey, "_")
	if index < 0 {
		return rawNodeKey
	}
	return rawNodeKey[:index]
}

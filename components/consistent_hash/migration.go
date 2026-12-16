package consistent_hash

import (
	"context"
	"errors"
	"math"
	"slices"
)

type Migrator func(ctx context.Context, dataKeys map[string]struct{}, from, to string) error

func (c *ConsistentHash) migrateIn(ctx context.Context, virtualScore int32, nodeID string) (from, to string, dataSet map[string]struct{}, _err error) {
	if c.migrator == nil {
		return
	}

	nodes, err := c.hashRing.Node(ctx, virtualScore)
	if err != nil {
		_err = err
		return
	}

	if len(nodes) > 1 {
		return
	}

	lastScore, err := c.hashRing.Floor(ctx, c.decreaseScore(virtualScore))
	if err != nil {
		_err = err
		return
	}

	if lastScore == -1 || lastScore == virtualScore {
		return
	}

	nextScore, err := c.hashRing.Ceiling(ctx, c.incrScore(virtualScore))
	if err != nil {
		_err = err
		return
	}

	if nextScore == -1 || nextScore == virtualScore {
		return
	}

	patternOne := lastScore > virtualScore
	patternTwo := nextScore < virtualScore
	if patternOne {
		lastScore -= math.MaxInt32
	}

	if patternTwo {
		virtualScore -= math.MaxInt32
		lastScore -= math.MaxInt32
	}

	nextNodes, err := c.hashRing.Node(ctx, nextScore)
	if err != nil {
		_err = err
		return
	}

	if len(nextNodes) == 0 {
		return
	}

	dataKeys, err := c.hashRing.DataKeys(ctx, c.getNodeID(nextNodes[0]))
	if err != nil {
		_err = err
		return
	}

	dataSet = make(map[string]struct{})
	for dataKey := range dataKeys {
		dataVirtualScore, scoreErr := c.hashScore(dataKey)
		if scoreErr != nil {
			_err = scoreErr
			return
		}
		if patternOne && dataVirtualScore > (lastScore+math.MaxInt32) {
			dataVirtualScore -= math.MaxInt32
		}

		if patternTwo {
			dataVirtualScore -= math.MaxInt32
		}

		if dataVirtualScore <= lastScore || dataVirtualScore > virtualScore {
			continue
		}

		dataSet[dataKey] = struct{}{}
	}

	return c.getNodeID(nextNodes[0]), nodeID, dataSet, nil
}

func (c *ConsistentHash) migrateOut(ctx context.Context, nodeID string, scores []int32) ([]migrationPlan, error) {
	keys, err := c.hashRing.DataKeys(ctx, nodeID)
	if err != nil || len(keys) == 0 {
		return nil, err
	}

	// Among the departing node's replicas, the clockwise ceiling of any
	// key it owns is its current replica. Equal scores share one arc.
	sorted := slices.Clone(scores)
	slices.Sort(sorted)
	byScore := make(map[int32]map[string]struct{})
	for key := range keys {
		hash, err := c.hashScore(key)
		if err != nil {
			return nil, err
		}
		i, _ := slices.BinarySearch(sorted, hash)
		score := sorted[i%len(sorted)]
		if byScore[score] == nil {
			byScore[score] = make(map[string]struct{})
		}
		byScore[score][key] = struct{}{}
	}

	var plans []migrationPlan
	for score, data := range byScore {
		to, err := c.nextOwner(ctx, score, nodeID)
		if err != nil {
			return nil, err
		}
		plans = append(plans, migrationPlan{from: nodeID, to: to, dataSet: data})
	}
	return plans, nil
}

// Include collocated replicas, skipping every occurrence of the departing node.
func (c *ConsistentHash) nextOwner(ctx context.Context, start int32, departing string) (string, error) {
	score := start
	seen := make(map[int32]bool)
	for !seen[score] {
		seen[score] = true
		nodes, err := c.hashRing.Node(ctx, score)
		if err != nil {
			return "", err
		}
		for _, raw := range nodes {
			if id := c.getNodeID(raw); id != departing {
				return id, nil
			}
		}
		score, err = c.hashRing.Ceiling(ctx, c.incrScore(score))
		if err != nil {
			return "", err
		}
		if score == -1 {
			break
		}
	}
	return "", errors.New("no other node")
}

func (c *ConsistentHash) incrScore(score int32) int32 {
	if score == math.MaxInt32-1 {
		return 0
	}
	return score + 1
}

func (c *ConsistentHash) decreaseScore(score int32) int32 {
	if score == 0 {
		return math.MaxInt32 - 1
	}
	return score - 1
}

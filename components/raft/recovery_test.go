package raft

import (
	"testing"
	"time"
)

func TestRestartRestoresVoteAndAppliedIndex(t *testing.T) {
	ms := NewMemoryStorage()
	if err := ms.Append([]Entry{{Index: 1, Term: 3}, {Index: 2, Term: 3}}); err != nil {
		t.Fatal(err)
	}
	if err := ms.SetHardState(HardState{Term: 3, Vote: 2, CommitIndex: 2}); err != nil {
		t.Fatal(err)
	}
	r := newRaft(&Config{ID: 1, Storage: ms, Applied: 1, peers: []uint64{1, 2, 3}})
	r.Step(Message{Type: MsgVote, From: 3, Term: 3, LogIndex: 2, LogTerm: 3})
	if r.Vote != 2 || len(r.msgs) != 1 || !r.msgs[0].Reject {
		t.Fatal("voted twice in term 3")
	}
	if entries := r.raftLog.nextEntries(); len(entries) != 1 || entries[0].Index != 2 {
		t.Fatalf("replay: %+v", entries)
	}
}

func TestLeaderReadAndReplicationAfterDroppedAppend(t *testing.T) {
	r := newRaft(&Config{ID: 1, Storage: NewMemoryStorage(), peers: []uint64{1, 2}})
	r.campaign(campaignElection)
	r.Step(Message{Type: MsgVoteResp, From: 9, Term: r.Term})
	if r.state != StateCandidate {
		t.Fatal("non-member elected leader")
	}
	r.Step(Message{Type: MsgVoteResp, From: 2, Term: r.Term})
	r.msgs = nil
	r.Step(Message{Type: MsgHeartbeatResp, From: 2, Term: r.Term})
	if len(r.msgs) != 1 || r.msgs[0].Type != MsgApp || len(r.msgs[0].Entries) != 1 {
		t.Fatalf("missing append retry: %+v", r.msgs)
	}
	r.Step(Message{Type: MsgAppResp, From: 2, Term: r.Term, LogIndex: 1})
	r.Step(Message{Type: MsgReadIndex, Entries: []Entry{{Data: []byte("read")}}})
	r.Step(Message{Type: MsgHeartbeatResp, From: 2, Term: r.Term, Context: []byte("read")})
	if len(r.readStates) != 1 || r.readStates[0].Index != 1 {
		t.Fatalf("quorum read failed: %+v", r.readStates)
	}
}

func TestVotePersistedBeforeReady(t *testing.T) {
	ms := NewMemoryStorage()
	n := StartNode(&Config{ID: 1, Storage: ms}, []Peer{{ID: 1}, {ID: 2}})
	defer n.Stop()
	if err := n.Step(t.Context(), Message{Type: MsgVote, Term: 2, From: 2}); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(time.Second)
	for {
		select {
		case rd := <-n.Ready():
			if len(rd.Message) > 0 {
				hs, _, err := ms.InitialState()
				if err != nil || hs.Vote != 2 || hs.Term != 2 {
					t.Fatalf("exposed vote before persistence: %+v, %v", hs, err)
				}
				return
			}
			n.Advance()
		case <-timeout:
			t.Fatal("missing vote response")
		}
	}
}

func TestLaggingVoterEchoesPreVoteTerm(t *testing.T) {
	r := newRaft(&Config{ID: 1, Storage: NewMemoryStorage(), peers: []uint64{1, 2}})
	r.Step(Message{Type: MsgPreVote, From: 2, Term: 5})
	if len(r.msgs) != 1 || r.msgs[0].Term != 5 || r.msgs[0].Reject || r.Term != 1 || r.Vote != None {
		t.Fatalf("pre-vote: %+v term=%d vote=%d", r.msgs, r.Term, r.Vote)
	}
}

func TestStepAcceptsForwardedProposal(t *testing.T) {
	n := StartNode(&Config{ID: 1, Storage: NewMemoryStorage()}, []Peer{{ID: 1}})
	defer n.Stop()
	if err := n.Campaign(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := n.Step(t.Context(), Message{Type: MsgProp, From: 2, Entries: []Entry{{Data: []byte("forwarded")}}}); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(time.Second)
	for {
		select {
		case rd := <-n.Ready():
			n.Advance()
			for _, ent := range rd.CommittedEntries {
				if string(ent.Data) == "forwarded" {
					return
				}
			}
		case <-timeout:
			t.Fatal("forwarded proposal not committed")
		}
	}
}

func TestRemovePeerRecomputesCommitAndPendingReads(t *testing.T) {
	r := newRaft(&Config{ID: 1, Storage: NewMemoryStorage(), peers: []uint64{1, 2}})
	r.campaign(campaignElection)
	r.Step(Message{Type: MsgVoteResp, From: 2, Term: r.Term})
	r.Step(Message{Type: MsgAppResp, From: 2, Term: r.Term, LogIndex: 1})
	r.Step(Message{Type: MsgReadIndex, Entries: []Entry{{Data: []byte("read")}}})
	r.Step(Message{Type: MsgProp, Entries: []Entry{{Data: []byte("write")}}})
	if r.raftLog.commitIndex != 1 {
		t.Fatal("unexpected initial commit")
	}
	r.applyConfChange(ConfChange{Type: ConfChangeRemoveNode, NodeID: 2})
	if r.raftLog.commitIndex != 2 || len(r.readStates) != 1 || r.readStates[0].Index != 1 {
		t.Fatalf("commit=%d, reads=%v", r.raftLog.commitIndex, r.readStates)
	}
}

func TestReadQuorumExcludesRemovedVoter(t *testing.T) {
	r := newRaft(&Config{ID: 1, Storage: NewMemoryStorage(), peers: []uint64{1, 2, 3, 4, 5}})
	r.campaign(campaignElection)
	for _, id := range []uint64{2, 3} {
		r.Step(Message{Type: MsgVoteResp, From: id, Term: r.Term})
	}
	r.Step(Message{Type: MsgAppResp, From: 2, Term: r.Term, LogIndex: 100})
	if r.prs[2].Match != 0 {
		t.Fatal("accepted an index beyond the last log entry")
	}
	for _, id := range []uint64{2, 3} {
		r.Step(Message{Type: MsgAppResp, From: id, Term: r.Term, LogIndex: 1})
	}
	ctx := []byte("read")
	r.Step(Message{Type: MsgReadIndex, Entries: []Entry{{Data: ctx}}})
	ack := func(id uint64) { r.Step(Message{Type: MsgHeartbeatResp, From: id, Term: r.Term, Context: ctx}) }
	ack(2)
	r.removeNode(2)
	ack(3)
	if len(r.readStates) != 0 {
		t.Fatal("counted removed voter")
	}
	ack(4)
	if len(r.readStates) != 1 {
		t.Fatal("missing quorum read")
	}
}

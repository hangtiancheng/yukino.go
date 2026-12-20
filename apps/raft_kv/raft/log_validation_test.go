package raft

import (
	"log/slog"
	"testing"
)

func TestRejectInvalidAppendWithoutChangingCommittedPrefix(t *testing.T) {
	for _, entries := range [][]LogEntry{
		{{Index: 1, Term: 1, Command: []byte("different")}},
		{{Index: 1, Term: 2, Command: []byte("conflict")}},
		{{Index: 1, Term: 1, Command: []byte("original")}, {Index: 2, Term: 2}, {Index: 4, Term: 2}},
	} {
		ps, err := NewPersister(t.TempDir(), 0)
		if err != nil {
			t.Fatal(err)
		}
		rf := &Raft{currentTerm: 2, commitIndex: 1, logs: []LogEntry{{Index: 1, Term: 1, Command: []byte("original")}}, logger: slog.Default(), persister: ps, shutdown: make(chan struct{})}
		var reply AppendEntriesReply
		rf.handleAppendEntries(&AppendEntriesArgs{Term: 2, Entries: entries, LeaderCommit: 4}, &reply)
		if reply.Success || rf.commitIndex != 1 || len(rf.logs) != 1 || string(rf.logs[0].Command) != "original" {
			t.Errorf("accepted invalid batch: %+v, log=%+v", reply, rf.logs)
		}
	}
}

func TestRejectPersistedLogGap(t *testing.T) {
	before := &Raft{currentTerm: 2, logs: []LogEntry{{Index: 2, Term: 2}}}
	if err := new(Raft).readPersist(before.persistDataLocked()); err == nil {
		t.Fatal("restored non-contiguous log")
	}
}

func TestLogCommandOwnership(t *testing.T) {
	ps, err := NewPersister(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	rf := &Raft{currentTerm: 1, persister: ps, shutdown: make(chan struct{})}
	args := &AppendEntriesArgs{Term: 1, Entries: []LogEntry{{Index: 1, Term: 1, Command: []byte("abc")}}, LeaderCommit: 1}
	var reply AppendEntriesReply
	rf.handleAppendEntries(args, &reply)
	if !reply.Success {
		t.Fatal("append failed")
	}
	args.Entries[0].Command[0] = 'x'
	msg := rf.getApplyLogsLocked()[0]
	if string(msg.Command) != "abc" {
		t.Errorf("input mutated applied log: %q", msg.Command)
	}
	msg.Command[1] = 'y'
	if string(rf.logs[0].Command) != "abc" {
		t.Error("applied command aliases log")
	}
}

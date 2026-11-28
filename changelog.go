package mega

// changelog.go: remembers which nodes the event stream changed, by the stream position (sn) after each batch, so a client can ask what changed since a position it saw instead of listing the tree again. Positions of an earlier session aren't known: the tree is fetched anew at login.

import (
	"encoding/json"
	"sync"
)

// maxChangeBatches bounds the batches kept; a position older than all of them is no longer known.
const maxChangeBatches = 4096

// NodeChange is a node the event stream added, changed, moved or deleted.
type NodeChange struct {
	Hash string
	// OldParent is the hash of the node that held it before the change; "" for a new node.
	OldParent string
}

type changeBatch struct {
	sn      string
	changes []NodeChange
}

type changeLog struct {
	mu sync.Mutex
	// base is the position before batches[0], or the current one when there are none.
	base    string
	batches []changeBatch
}

func (l *changeLog) reset(sn string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.base = sn
	l.batches = nil
}

func (l *changeLog) add(sn string, changes []NodeChange) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if sn == "" || sn == l.position() {
		return
	}
	l.batches = append(l.batches, changeBatch{sn: sn, changes: changes})
	if len(l.batches) > maxChangeBatches {
		l.base = l.batches[0].sn
		l.batches = l.batches[1:]
	}
}

// position is where the log stands; l.mu must be held.
func (l *changeLog) position() string {
	if len(l.batches) == 0 {
		return l.base
	}
	return l.batches[len(l.batches)-1].sn
}

// ChangePosition returns the event-stream position the node tree reflects, for ChangesSince.
func (m *Mega) ChangePosition() string {
	m.changes.mu.Lock()
	defer m.changes.mu.Unlock()
	return m.changes.position()
}

// ChangesSince returns the nodes the event stream changed after position sn, each once with its parent before the first of those changes, and the position after them. ok is false when the log doesn't reach back to sn (a position of an earlier session, or too many batches since); next is then the current position.
func (m *Mega) ChangesSince(sn string) (next string, changes []NodeChange, ok bool) {
	m.changes.mu.Lock()
	defer m.changes.mu.Unlock()
	next = m.changes.position()
	start := -1
	if sn == m.changes.base {
		start = 0
	} else {
		for i, b := range m.changes.batches {
			if b.sn == sn {
				start = i + 1
				break
			}
		}
	}
	if sn == "" || start < 0 {
		return next, nil, false
	}
	seen := map[string]bool{}
	for _, b := range m.changes.batches[start:] {
		for _, c := range b.changes {
			if !seen[c.Hash] {
				seen[c.Hash] = true
				changes = append(changes, c)
			}
		}
	}
	return next, changes, true
}

// nodeChanges returns the nodes event evRaw of type cmd changes, read before it is applied.
func (m *Mega) nodeChanges(cmd string, evRaw []byte) []NodeChange {
	if cmd != "t" && cmd != "u" && cmd != "d" {
		return nil
	}
	var ev FSEvent
	if err := json.Unmarshal(evRaw, &ev); err != nil {
		return nil
	}
	hashes := []string{ev.N}
	if cmd == "t" {
		hashes = hashes[:0]
		for _, f := range ev.T.Files {
			hashes = append(hashes, f.Hash)
		}
	}
	m.FS.mutex.Lock()
	defer m.FS.mutex.Unlock()
	changes := make([]NodeChange, 0, len(hashes))
	for _, h := range hashes {
		c := NodeChange{Hash: h}
		if n := m.FS.hashLookup(h); n != nil && n.parent != nil {
			c.OldParent = n.parent.hash
		}
		changes = append(changes, c)
	}
	return changes
}

package mega

import (
	"fmt"
	"reflect"
	"testing"
)

func TestChangesSince(t *testing.T) {
	m := New()
	m.changes.reset("s0")
	m.changes.add("s1", []NodeChange{{Hash: "a", OldParent: "p"}, {Hash: "b"}})
	m.changes.add("s2", []NodeChange{{Hash: "a", OldParent: "q"}})
	m.changes.add("s2", []NodeChange{{Hash: "ignored"}})

	if got := m.ChangePosition(); got != "s2" {
		t.Fatalf("position %q", got)
	}
	next, changes, ok := m.ChangesSince("s0")
	want := []NodeChange{{Hash: "a", OldParent: "p"}, {Hash: "b"}}
	if next != "s2" || !ok || !reflect.DeepEqual(changes, want) {
		t.Fatalf("since s0: %q %v %v", next, changes, ok)
	}
	next, changes, ok = m.ChangesSince("s1")
	if next != "s2" || !ok || !reflect.DeepEqual(changes, []NodeChange{{Hash: "a", OldParent: "q"}}) {
		t.Fatalf("since s1: %q %v %v", next, changes, ok)
	}
	next, changes, ok = m.ChangesSince("s2")
	if next != "s2" || !ok || len(changes) != 0 {
		t.Fatalf("since s2: %q %v %v", next, changes, ok)
	}
	if next, _, ok = m.ChangesSince("other"); ok || next != "s2" {
		t.Fatalf("unknown position: %q %v", next, ok)
	}
	if _, _, ok = m.ChangesSince(""); ok {
		t.Fatal("empty position known")
	}
}

func TestChangesSinceForgetsOldBatches(t *testing.T) {
	m := New()
	m.changes.reset("s0")
	for i := 1; i <= maxChangeBatches+1; i++ {
		m.changes.add(fmt.Sprint("s", i), []NodeChange{{Hash: fmt.Sprint(i)}})
	}
	if _, _, ok := m.ChangesSince("s0"); ok {
		t.Fatal("s0 still known")
	}
	_, changes, ok := m.ChangesSince("s1")
	if !ok || len(changes) != maxChangeBatches {
		t.Fatalf("since s1: %d %v", len(changes), ok)
	}
}

func TestParents(t *testing.T) {
	fs := newMegaFS()
	node := func(hash string, parent *Node) *Node {
		n := &Node{fs: fs, hash: hash, parent: parent}
		fs.lookup[hash] = n
		parent.addChild(n)
		return n
	}
	root := node("root", nil)
	dir := node("dir", root)
	file := node("file", dir)

	parents, ok := fs.Parents(file)
	if !ok || len(parents) != 2 || parents[0] != dir || parents[1] != root {
		t.Fatalf("attached: %v %v", parents, ok)
	}
	// A deleted folder leaves its children in the lookup map with stale parent links.
	root.removeChild(dir)
	delete(fs.lookup, "dir")
	if _, ok := fs.Parents(file); ok {
		t.Fatal("child of a deleted folder still attached")
	}
	// A move removes the node from its parent before re-adding it.
	other := node("other", root)
	moved := node("moved", other)
	other.removeChild(moved)
	if _, ok := fs.Parents(moved); ok {
		t.Fatal("node in the middle of a move attached")
	}
}

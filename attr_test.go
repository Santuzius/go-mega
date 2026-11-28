package mega

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/t3rm1n4l/go-mega/fingerprint"
)

func TestFileAttrKeepsAttributesItDoesNotName(t *testing.T) {
	var attr FileAttr
	in := `{"n":"a.txt","c":"AAAA","lbl":3,"fav":1,"s4":{"x":[1,2]}}`
	if err := json.Unmarshal([]byte(in), &attr); err != nil {
		t.Fatal(err)
	}
	if attr.Name != "a.txt" || attr.Fingerprint != "AAAA" {
		t.Fatalf("got %+v", attr)
	}
	attr.Name = "b.txt"
	out, err := json.Marshal(attr)
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	_ = json.Unmarshal(out, &got)
	_ = json.Unmarshal([]byte(`{"n":"b.txt","c":"AAAA","lbl":3,"fav":1,"s4":{"x":[1,2]}}`), &want)
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("got %s, want %s", gotJSON, wantJSON)
	}
}

func TestFileAttrWithoutFingerprintWritesNone(t *testing.T) {
	out, err := json.Marshal(FileAttr{Name: "d"})
	if err != nil || string(out) != `{"n":"d"}` {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestAttributesSurviveEncryption(t *testing.T) {
	key := make([]byte, 16)
	var attr FileAttr
	if err := json.Unmarshal([]byte(`{"n":"x","c":"QQ","lbl":2}`), &attr); err != nil {
		t.Fatal(err)
	}
	data, err := encryptAttr(key, attr)
	if err != nil {
		t.Fatal(err)
	}
	back, err := decryptAttr(key, data)
	if err != nil || back.Name != "x" || back.Fingerprint != "QQ" || string(back.other["lbl"]) != "2" {
		t.Fatalf("got %+v, %v", back, err)
	}
}

func TestNodeModTimeComesFromTheFingerprint(t *testing.T) {
	fs := newMegaFS()
	node := &Node{fs: fs, ntype: FILE}
	if _, ok := node.GetModTime(); ok {
		t.Fatal("a time without a fingerprint")
	}
	node.attr.Fingerprint = fingerprint.Encode(fingerprint.CRC{1}, 1758182032)
	got, ok := node.GetModTime()
	if !ok || !got.Equal(time.Unix(1758182032, 0)) {
		t.Fatalf("got %v, %v", got, ok)
	}
}

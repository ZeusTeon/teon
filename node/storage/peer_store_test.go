package storage

import (
	"path/filepath"
	"testing"
)

func TestPeerStoreNormalizesAndPersistsPeers(t *testing.T) {
	store := NewPeerStore(filepath.Join(t.TempDir(), "peers.json"))

	if err := store.SavePeers([]string{
		" https://node1.example.com/ ",
		"https://node2.example.com",
		"https://node1.example.com",
		"",
	}); err != nil {
		t.Fatal(err)
	}

	peers, err := store.LoadPeers()
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 2 {
		t.Fatalf("expected 2 peers, got %d: %+v", len(peers), peers)
	}
	if peers[0] != "https://node1.example.com" || peers[1] != "https://node2.example.com" {
		t.Fatalf("unexpected peers: %+v", peers)
	}
}

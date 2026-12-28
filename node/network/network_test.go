package network

import (
	"fmt"
	"testing"

	"teon.network/blockchain"
)

func TestNormalizePeerURL(t *testing.T) {
	valid, err := NormalizePeerURL(" https://node.example.com/ ")
	if err != nil {
		t.Fatal(err)
	}
	if valid != "https://node.example.com" {
		t.Fatalf("unexpected normalized URL: %s", valid)
	}

	invalid := []string{
		"",
		"file:///etc/passwd",
		"https://user:secret@node.example.com",
		"https://node.example.com/api",
		"https://node.example.com?peer=1",
	}
	for _, value := range invalid {
		if _, err := NormalizePeerURL(value); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}

func TestNodeCapsPeerList(t *testing.T) {
	node := NewNode("node-a", "http://127.0.0.1:8080", blockchain.NewBlockchain())
	for i := 0; i < MaxPeers; i++ {
		if !node.AddPeer(fmt.Sprintf("http://127.0.0.1:%d", 9000+i)) {
			t.Fatalf("expected peer %d to be accepted", i)
		}
	}
	if node.AddPeer("http://127.0.0.1:12000") {
		t.Fatal("expected peer above the cap to be rejected")
	}
}

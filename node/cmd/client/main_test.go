package main

import (
	"bufio"
	"strings"
	"testing"

	"teon.network/wallet"
)

func TestFailedCreationKeepsActiveWallet(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TEON_PROJECT_DIR", dir)
	t.Setenv("TEON_DATA_DIR", dir)
	t.Setenv("TEON_WALLET_DIR", dir)
	current, err := wallet.CreateWallet("saved")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := current.ExportToProjectWalletDir(); err != nil {
		t.Fatal(err)
	}
	client := &ClientApp{wallet: current, reader: bufio.NewReader(strings.NewReader("saved\n"))}
	client.CreateWallet()
	if client.wallet != current {
		t.Fatal("switched to an unsaved wallet")
	}
}

func TestReadMenuChoiceStopsOnEOF(t *testing.T) {
	choice, ok := readMenuChoice(bufio.NewReader(strings.NewReader("")))
	if ok || choice != "" {
		t.Fatalf("expected EOF to stop input, got choice %q and ok=%t", choice, ok)
	}
}

func TestReadMenuChoiceAcceptsPartialFinalInput(t *testing.T) {
	choice, ok := readMenuChoice(bufio.NewReader(strings.NewReader("12")))
	if !ok || choice != "12" {
		t.Fatalf("expected partial final choice 12, got %q and ok=%t", choice, ok)
	}
}

package main

import (
	"bufio"
	"strings"
	"testing"
)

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

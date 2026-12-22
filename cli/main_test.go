package main

import (
	"bufio"
	"strings"
	"testing"
)

func TestReadReplyReturnsOneWholeReplyAtATime(t *testing.T) {
	replies := []string{
		"PONG",
		"Data from docs:\n{\n  \"a\": {\n    \"values\": [\n      1\n    ]\n  }\n}",
		"TOPK Results from Table: docs\n[\n  {\n    \"ID\": \"a\"\n  }\n]",
		"TOPK Results from Table: docs\nnull",
		"Data from docs:\n{}",
		"Table does not exist",
	}
	r := bufio.NewReader(strings.NewReader(strings.Join(replies, "\n") + "\n"))
	for i, want := range replies {
		got, err := readReply(r)
		if err != nil {
			t.Fatalf("reply %d: %v", i, err)
		}
		if got != want {
			t.Fatalf("reply %d:\ngot  %q\nwant %q", i, got, want)
		}
	}
}

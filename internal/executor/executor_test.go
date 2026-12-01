package executor

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBudgetRows(t *testing.T) {
	b := NewBudget(Limits{MaxRows: 2})
	first, second := b.Add(10), b.Add(10)
	if first != "" || second != "" {
		t.Fatal("first two rows must fit")
	}
	if got := b.Add(10); got != "rows" {
		t.Fatalf("third row: %q, want rows", got)
	}
	if b.Rows != 2 || b.Bytes != 20 {
		t.Errorf("rejected row was counted: %+v", b)
	}
}

func TestBudgetBytes(t *testing.T) {
	b := NewBudget(Limits{MaxBytes: 25})
	if b.Add(20) != "" {
		t.Fatal("first row must fit")
	}
	if got := b.Add(10); got != "bytes" {
		t.Fatalf("second row: %q, want bytes", got)
	}
	if b.Add(5) != "" {
		t.Error("a smaller row that fits is still accepted")
	}
}

func TestBudgetUnlimited(t *testing.T) {
	b := NewBudget(Limits{})
	for i := 0; i < 10000; i++ {
		if b.Add(1000) != "" {
			t.Fatal("zero limits must not truncate")
		}
	}
}

func TestSizeOf(t *testing.T) {
	if SizeOf(nil) != 1 || SizeOf("abcd") != 6 || SizeOf(int64(5)) != 8 || SizeOf(true) != 1 {
		t.Error("unexpected sizes")
	}
}

func TestCollector(t *testing.T) {
	var c Collector
	_ = c.ResultSet(0, []Column{{Name: "a"}})
	_ = c.Rows(0, [][]Value{{int64(1)}, {int64(2)}})
	_ = c.ResultSet(1, []Column{{Name: "b"}})
	_ = c.Rows(1, [][]Value{{"x"}})
	_ = c.Message(Message{Kind: "info", Text: "hi"})
	if len(c.Data) != 2 || len(c.Data[0]) != 2 || c.Data[1][0][0] != "x" || len(c.Messages) != 1 {
		t.Fatalf("unexpected collector state: %+v", c)
	}
}

func TestAddMessageCapsCountAndText(t *testing.T) {
	var s Summary
	delivered := 0
	for i := 0; i < MaxMessages+100; i++ {
		kind := "info"
		if i%2 == 0 {
			kind = "error"
		}
		if m, ok := s.AddMessage(Message{Kind: kind, Text: "x", Batch: 1, AfterResultSet: 3}); ok {
			delivered++
			if i == MaxMessages && (m.Text != TooManyMessages || m.Kind != "info" || m.Batch != 1 || m.AfterResultSet != 3) {
				t.Fatalf("first dropped message: got %+v, want the notice", m)
			}
		}
	}
	if len(s.Messages) != MaxMessages+1 || delivered != MaxMessages+1 {
		t.Fatalf("kept %d, delivered %d; want %d (the cap plus one notice)", len(s.Messages), delivered, MaxMessages+1)
	}
	if s.MessagesDropped != 100 {
		t.Errorf("MessagesDropped = %d, want 100", s.MessagesDropped)
	}
	if s.ErrorCount != (MaxMessages+100)/2 {
		t.Errorf("ErrorCount = %d: errors must be counted even when not kept", s.ErrorCount)
	}
}

func TestAddMessageTruncatesLongText(t *testing.T) {
	var s Summary
	long := strings.Repeat("é", MaxMessageText+10)
	m, _ := s.AddMessage(Message{Kind: "info", Text: long})
	if n := utf8.RuneCountInString(m.Text); n != MaxMessageText+1 || !strings.HasSuffix(m.Text, "…") || !utf8.ValidString(m.Text) {
		t.Fatalf("truncated to %d characters (valid UTF-8: %v), want %d plus an ellipsis", n, utf8.ValidString(m.Text), MaxMessageText)
	}
	short := strings.Repeat("é", MaxMessageText)
	if m, _ := s.AddMessage(Message{Text: short}); m.Text != short {
		t.Error("text at the limit must be kept whole")
	}
}

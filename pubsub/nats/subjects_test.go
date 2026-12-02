package nats

import (
	"slices"
	"testing"
)

func TestStreamSubjects(t *testing.T) {
	got := streamSubjects(Config{Subjects: []string{"orders.>", "pay.created", "pay.*"}, DeadLetter: ".dlq"})
	// orders.> already covers its dead letters; pay.*.dlq covers pay.created.dlq.
	if want := []string{"orders.>", "pay.created", "pay.*", "pay.*.dlq"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := streamSubjects(Config{Subjects: []string{"a"}}); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("no dead letter: %v", got)
	}
}

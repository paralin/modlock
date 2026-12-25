package guest

import "testing"

// TestStreamsLimit serves each guest up to the limit, whatever others hold,
// and forgets a guest with its last stream.
func TestStreamsLimit(t *testing.T) {
	// Fill one guest's streams.
	var streams Streams
	var ends []func()
	for range MaxStreams {
		end, ok := streams.Take("loud")
		if !ok {
			t.Fatalf("refused stream %d", len(ends)+1)
		}
		ends = append(ends, end)
	}
	if end, ok := streams.Take("loud"); ok || end != nil {
		t.Error("took a stream past the limit")
	}

	// Another guest is served, and an ended stream makes room for one.
	other, ok := streams.Take("quiet")
	if !ok {
		t.Fatal("one guest's streams count against another")
	}
	ends[0]()
	if ends[0], ok = streams.Take("loud"); !ok {
		t.Error("an ended stream still counts")
	}
	if _, ok := streams.Take("loud"); ok {
		t.Error("one ended stream made room for two")
	}

	// Nothing is kept once all end.
	other()
	for _, end := range ends {
		end()
	}
	if len(streams.open) != 0 {
		t.Errorf("still counts %v", streams.open)
	}
}

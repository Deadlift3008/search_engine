package embedding

import "testing"

func TestNewRejectsEmptyAddressAndDims(t *testing.T) {
	if _, err := New("", 384); err == nil {
		t.Fatal("expected address error")
	}
	if _, err := New("localhost:50051", 0); err == nil {
		t.Fatal("expected dims error")
	}
}

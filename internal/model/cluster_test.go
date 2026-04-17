package model

import (
	"errors"
	"strings"
	"testing"
)

func TestRecordErr_SetsPartialAndAppends(t *testing.T) {
	s := &ClusterState{}
	s.RecordErr("list events", errors.New("boom"))

	if !s.Partial {
		t.Error("Partial should be true after RecordErr")
	}
	if len(s.CollectionErrors) != 1 {
		t.Fatalf("CollectionErrors len = %d, want 1", len(s.CollectionErrors))
	}
	if !strings.Contains(s.CollectionErrors[0], "list events") {
		t.Errorf("error entry missing op: %q", s.CollectionErrors[0])
	}
	if !strings.Contains(s.CollectionErrors[0], "boom") {
		t.Errorf("error entry missing err text: %q", s.CollectionErrors[0])
	}
}

func TestRecordErr_NilErrorIsNoop(t *testing.T) {
	s := &ClusterState{}
	s.RecordErr("list events", nil)

	if s.Partial {
		t.Error("Partial should stay false when err is nil")
	}
	if len(s.CollectionErrors) != 0 {
		t.Errorf("CollectionErrors should remain empty, got %v", s.CollectionErrors)
	}
}

func TestRecordErr_Accumulates(t *testing.T) {
	s := &ClusterState{}
	s.RecordErr("list events", errors.New("boom"))
	s.RecordErr("list services", errors.New("bang"))

	if len(s.CollectionErrors) != 2 {
		t.Fatalf("CollectionErrors len = %d, want 2", len(s.CollectionErrors))
	}
}

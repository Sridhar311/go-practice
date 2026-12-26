package main

import (
	"errors"
	"sync"
	"testing"
)

func TestStoreCreateAndGet(t *testing.T) {
	s := NewStore()

	created := s.Create("buy milk")
	if created.ID != 1 {
		t.Errorf("first id = %d, want 1", created.ID)
	}

	got, err := s.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "buy milk" || got.Done {
		t.Errorf("got %+v", got)
	}
}

func TestStoreUpdateOnlyChangesSentFields(t *testing.T) {
	s := NewStore()
	todo := s.Create("read book")

	done := true
	updated, err := s.Update(todo.ID, nil, &done)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !updated.Done {
		t.Error("done was not set")
	}
	if updated.Title != "read book" {
		t.Errorf("title changed to %q", updated.Title)
	}
}

func TestStoreMissingTodo(t *testing.T) {
	s := NewStore()
	title := "x"

	if _, err := s.Get(42); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get: err = %v, want ErrNotFound", err)
	}
	if _, err := s.Update(42, &title, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update: err = %v, want ErrNotFound", err)
	}
	if err := s.Delete(42); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete: err = %v, want ErrNotFound", err)
	}
}

func TestStoreListFilter(t *testing.T) {
	s := NewStore()
	s.Create("a")
	b := s.Create("b")
	s.Create("c")

	done := true
	s.Update(b.ID, nil, &done)

	tests := []struct {
		name   string
		filter *bool
		want   int
	}{
		{"all", nil, 3},
		{"done", ptr(true), 1},
		{"not done", ptr(false), 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := len(s.List(tt.filter)); got != tt.want {
				t.Errorf("got %d todos, want %d", got, tt.want)
			}
		})
	}
}

// run with -race to make sure the mutex is doing its job
func TestStoreConcurrentCreate(t *testing.T) {
	s := NewStore()
	const n = 100

	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { s.Create("task") })
	}
	wg.Wait()

	seen := make(map[int]bool)
	for _, todo := range s.List(nil) {
		if seen[todo.ID] {
			t.Fatalf("duplicate id %d", todo.ID)
		}
		seen[todo.ID] = true
	}
	if len(seen) != n {
		t.Errorf("got %d todos, want %d", len(seen), n)
	}
}

func ptr[T any](v T) *T { return &v }

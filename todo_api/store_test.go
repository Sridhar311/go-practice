package main

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
)

// eachStore runs the same test against every TodoStore implementation.
func eachStore(t *testing.T, test func(t *testing.T, s TodoStore)) {
	t.Run("memory", func(t *testing.T) {
		test(t, NewMemoryStore())
	})
	t.Run("postgres", func(t *testing.T) {
		test(t, newPostgres(t))
	})
}

// newPostgres gives each test an empty todos table. Point TEST_DATABASE_URL
// at a throwaway database, never the real one.
func newPostgres(t *testing.T) *PostgresStore {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}

	s, err := OpenPostgres(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	if _, err := s.pool.Exec(context.Background(), `TRUNCATE todos RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}
	return s
}

func mustCreate(t *testing.T, s TodoStore, title string) Todo {
	t.Helper()
	todo, err := s.Create(context.Background(), title)
	if err != nil {
		t.Fatalf("Create(%q): %v", title, err)
	}
	return todo
}

func TestStoreCreateAndGet(t *testing.T) {
	eachStore(t, func(t *testing.T, s TodoStore) {
		ctx := context.Background()

		created := mustCreate(t, s, "buy milk")
		if created.ID != 1 {
			t.Errorf("first id = %d, want 1", created.ID)
		}

		got, err := s.Get(ctx, created.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.Title != "buy milk" || got.Done {
			t.Errorf("got %+v", got)
		}
		if !got.CreatedAt.Equal(created.CreatedAt) {
			t.Errorf("created_at = %v, want %v", got.CreatedAt, created.CreatedAt)
		}
	})
}

func TestStoreUpdateOnlyChangesSentFields(t *testing.T) {
	eachStore(t, func(t *testing.T, s TodoStore) {
		ctx := context.Background()
		todo := mustCreate(t, s, "read book")

		updated, err := s.Update(ctx, todo.ID, nil, ptr(true))
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if !updated.Done {
			t.Error("done was not set")
		}
		if updated.Title != "read book" {
			t.Errorf("title changed to %q", updated.Title)
		}

		updated, err = s.Update(ctx, todo.ID, ptr("read two books"), nil)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if !updated.Done || updated.Title != "read two books" {
			t.Errorf("after title update: %+v", updated)
		}
	})
}

func TestStoreMissingTodo(t *testing.T) {
	eachStore(t, func(t *testing.T, s TodoStore) {
		ctx := context.Background()

		if _, err := s.Get(ctx, 42); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get: err = %v, want ErrNotFound", err)
		}
		if _, err := s.Update(ctx, 42, ptr("x"), nil); !errors.Is(err, ErrNotFound) {
			t.Errorf("Update: err = %v, want ErrNotFound", err)
		}
		if err := s.Delete(ctx, 42); !errors.Is(err, ErrNotFound) {
			t.Errorf("Delete: err = %v, want ErrNotFound", err)
		}
	})
}

func TestStoreListFilter(t *testing.T) {
	eachStore(t, func(t *testing.T, s TodoStore) {
		mustCreate(t, s, "a")
		b := mustCreate(t, s, "b")
		mustCreate(t, s, "c")
		s.Update(context.Background(), b.ID, nil, ptr(true))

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
				list, err := s.List(context.Background(), tt.filter)
				if err != nil {
					t.Fatal(err)
				}
				if len(list) != tt.want {
					t.Errorf("got %d todos, want %d", len(list), tt.want)
				}
			})
		}
	})
}

func TestStoreConcurrentCreate(t *testing.T) {
	eachStore(t, func(t *testing.T, s TodoStore) {
		const n = 100

		var wg sync.WaitGroup
		for range n {
			wg.Go(func() {
				if _, err := s.Create(context.Background(), "task"); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()

		list, err := s.List(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		seen := make(map[int]bool)
		for _, todo := range list {
			if seen[todo.ID] {
				t.Fatalf("duplicate id %d", todo.ID)
			}
			seen[todo.ID] = true
		}
		if len(seen) != n {
			t.Errorf("got %d todos, want %d", len(seen), n)
		}
	})
}

func TestPostgresKeepsTodosAfterReconnect(t *testing.T) {
	first := newPostgres(t)
	mustCreate(t, first, "survive restart")
	first.Close()

	second, err := OpenPostgres(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	got, err := second.Get(context.Background(), 1)
	if err != nil {
		t.Fatalf("Get after reopen: %v", err)
	}
	if got.Title != "survive restart" {
		t.Errorf("title = %q", got.Title)
	}
}

func ptr[T any](v T) *T { return &v }

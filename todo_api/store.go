package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

var ErrNotFound = errors.New("todo not found")

type Todo struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Done      bool      `json:"done"`
	CreatedAt time.Time `json:"created_at"`
}

// TodoStore is what the handlers need. Both the memory and sqlite stores
// satisfy it, so the handlers don't care which one they get.
type TodoStore interface {
	List(ctx context.Context, done *bool) ([]Todo, error)
	Get(ctx context.Context, id int) (Todo, error)
	Create(ctx context.Context, title string) (Todo, error)
	Update(ctx context.Context, id int, title *string, done *bool) (Todo, error)
	Delete(ctx context.Context, id int) error
}

type MemoryStore struct {
	mu     sync.RWMutex
	todos  map[int]Todo
	nextID int
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{todos: make(map[int]Todo), nextID: 1}
}

func (s *MemoryStore) List(_ context.Context, done *bool) ([]Todo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]Todo, 0, len(s.todos))
	for _, t := range s.todos {
		if done != nil && t.Done != *done {
			continue
		}
		list = append(list, t)
	}
	slices.SortFunc(list, func(a, b Todo) int { return a.ID - b.ID })
	return list, nil
}

func (s *MemoryStore) Get(_ context.Context, id int) (Todo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	t, ok := s.todos[id]
	if !ok {
		return Todo{}, ErrNotFound
	}
	return t, nil
}

func (s *MemoryStore) Create(_ context.Context, title string) (Todo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := Todo{ID: s.nextID, Title: title, CreatedAt: time.Now().UTC()}
	s.todos[t.ID] = t
	s.nextID++
	return t, nil
}

func (s *MemoryStore) Update(_ context.Context, id int, title *string, done *bool) (Todo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t, ok := s.todos[id]
	if !ok {
		return Todo{}, ErrNotFound
	}
	if title != nil {
		t.Title = *title
	}
	if done != nil {
		t.Done = *done
	}
	s.todos[id] = t
	return t, nil
}

func (s *MemoryStore) Delete(_ context.Context, id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.todos[id]; !ok {
		return ErrNotFound
	}
	delete(s.todos, id)
	return nil
}

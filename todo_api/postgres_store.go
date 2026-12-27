package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
CREATE TABLE IF NOT EXISTS todos (
	id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	title      TEXT        NOT NULL,
	done       BOOLEAN     NOT NULL DEFAULT false,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const todoColumns = `id, title, done, created_at`

type PostgresStore struct {
	pool *pgxpool.Pool
}

func OpenPostgres(ctx context.Context, url string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	if _, err := pool.Exec(ctx, schema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Close() {
	s.pool.Close()
}

func (s *PostgresStore) List(ctx context.Context, done *bool) ([]Todo, error) {
	// a nil filter is NULL, which matches every row
	rows, err := s.pool.Query(ctx,
		`SELECT `+todoColumns+` FROM todos
		 WHERE $1::boolean IS NULL OR done = $1
		 ORDER BY id`, done)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []Todo{}
	for rows.Next() {
		t, err := scanTodo(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (s *PostgresStore) Get(ctx context.Context, id int) (Todo, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+todoColumns+` FROM todos WHERE id = $1`, id)
	return scanTodo(row)
}

func (s *PostgresStore) Create(ctx context.Context, title string) (Todo, error) {
	row := s.pool.QueryRow(ctx,
		`INSERT INTO todos (title) VALUES ($1) RETURNING `+todoColumns, title)
	return scanTodo(row)
}

func (s *PostgresStore) Update(ctx context.Context, id int, title *string, done *bool) (Todo, error) {
	row := s.pool.QueryRow(ctx,
		`UPDATE todos
		 SET title = COALESCE($2, title), done = COALESCE($3, done)
		 WHERE id = $1
		 RETURNING `+todoColumns, id, title, done)
	return scanTodo(row)
}

func (s *PostgresStore) Delete(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM todos WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func scanTodo(row pgx.Row) (Todo, error) {
	var t Todo
	err := row.Scan(&t.ID, &t.Title, &t.Done, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Todo{}, ErrNotFound
	}
	if err != nil {
		return Todo{}, err
	}
	t.CreatedAt = t.CreatedAt.UTC()
	return t, nil
}

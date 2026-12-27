package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func newTestHandler() http.Handler {
	srv := &server{store: NewMemoryStore()}
	return srv.routes()
}

func send(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatalf("decode response: %v\nbody: %s", err, rec.Body.String())
	}
	return v
}

func TestHealth(t *testing.T) {
	rec := send(t, newTestHandler(), "GET", "/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
}

func TestCreateTodo(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		status  int
		wantErr string
	}{
		{"valid", `{"title":"learn testing"}`, 201, ""},
		{"trims spaces", `{"title":"  spaced  "}`, 201, ""},
		{"empty title", `{"title":""}`, 422, "title is required"},
		{"only spaces", `{"title":"   "}`, 422, "title is required"},
		{"too long", `{"title":"` + strings.Repeat("a", 201) + `"}`, 422, "at most 200"},
		{"unknown field", `{"titel":"typo"}`, 400, "unknown field"},
		{"empty body", ``, 400, "body is empty"},
		{"not json", `hello`, 400, "invalid json"},
		{"two objects", `{"title":"a"}{"title":"b"}`, 400, "single json object"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := send(t, newTestHandler(), "POST", "/todos", tt.body)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d\nbody: %s", rec.Code, tt.status, rec.Body)
			}

			if tt.wantErr != "" {
				got := decode[map[string]string](t, rec)["error"]
				if !strings.Contains(got, tt.wantErr) {
					t.Errorf("error = %q, want it to contain %q", got, tt.wantErr)
				}
				return
			}

			todo := decode[Todo](t, rec)
			if strings.TrimSpace(todo.Title) != todo.Title {
				t.Errorf("title not trimmed: %q", todo.Title)
			}
			if loc := rec.Header().Get("Location"); loc != "/todos/1" {
				t.Errorf("location = %q, want /todos/1", loc)
			}
		})
	}
}

func TestTodoLifecycle(t *testing.T) {
	h := newTestHandler()

	rec := send(t, h, "POST", "/todos", `{"title":"write tests"}`)
	if rec.Code != 201 {
		t.Fatalf("create: status %d", rec.Code)
	}

	rec = send(t, h, "PATCH", "/todos/1", `{"done":true}`)
	if rec.Code != 200 {
		t.Fatalf("update: status %d", rec.Code)
	}
	if todo := decode[Todo](t, rec); !todo.Done || todo.Title != "write tests" {
		t.Errorf("after update: %+v", todo)
	}

	rec = send(t, h, "GET", "/todos?done=true", "")
	if list := decode[[]Todo](t, rec); len(list) != 1 {
		t.Errorf("done list has %d todos, want 1", len(list))
	}

	rec = send(t, h, "DELETE", "/todos/1", "")
	if rec.Code != 204 {
		t.Fatalf("delete: status %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("204 should have no body, got %q", rec.Body)
	}

	rec = send(t, h, "GET", "/todos/1", "")
	if rec.Code != 404 {
		t.Errorf("get after delete: status %d, want 404", rec.Code)
	}
}

func TestListStartsEmpty(t *testing.T) {
	rec := send(t, newTestHandler(), "GET", "/todos", "")
	if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
		t.Errorf("body = %s, want []", body)
	}
}

func TestBadRequests(t *testing.T) {
	h := newTestHandler()
	send(t, h, "POST", "/todos", `{"title":"exists"}`)

	tests := []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/todos/abc", "", 400},
		{"GET", "/todos/0", "", 400},
		{"GET", "/todos/-5", "", 400},
		{"GET", "/todos/99", "", 404},
		{"GET", "/todos?done=maybe", "", 400},
		{"PATCH", "/todos/1", `{}`, 422},
		{"PATCH", "/todos/1", `{"title":" "}`, 422},
		{"PATCH", "/todos/99", `{"done":true}`, 404},
		{"DELETE", "/todos/99", "", 404},
		{"PUT", "/todos/1", "", 405},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := send(t, h, tt.method, tt.path, tt.body)
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d\nbody: %s", rec.Code, tt.status, rec.Body)
			}
		})
	}
}

func TestPanicReturns500(t *testing.T) {
	h := recoverPanics(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))

	rec := send(t, h, "GET", "/", "")
	if rec.Code != 500 {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

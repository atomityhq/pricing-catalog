package fargate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadSourceHTTPSuccess(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		}),
	)
	defer server.Close()

	c := New(nil)

	data, err := c.readSource(
		context.Background(),
		nil,
		server.URL,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(data) != `{"status":"success"}` {
		t.Fatalf("unexpected response: %s", data)
	}
}

func TestReadSourceHTTPFailure(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}),
	)
	defer server.Close()

	c := New(nil)

	_, err := c.readSource(
		context.Background(),
		nil,
		server.URL,
	)

	if err == nil {
		t.Fatal("expected HTTP error")
	}
}

func TestReadSourceInvalidURL(t *testing.T) {
	c := New(nil)

	_, err := c.readSource(
		context.Background(),
		nil,
		":invalid-url",
	)

	if err == nil {
		t.Fatal("expected invalid URL error")
	}
}

func TestReadSourceCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := New(nil)

	_, err := c.readSource(ctx, nil, sourceURL)

	if err == nil {
		t.Fatal("expected context cancellation error")
	}
}
